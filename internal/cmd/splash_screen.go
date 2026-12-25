package cmd

import (
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/x/term"
)

// launcherAltScreenEnv is how the launcher tells the core that it took the
// alternate screen for the splash and will hand the terminal back when the
// core exits.
//
// It is set on every launch: "1" for the TUI, "0" for a one-shot command. Its
// presence alone therefore does not mean the screen is the launcher's. A
// launcher from before this variable existed does not set it at all, and the
// core then takes the screen itself, exactly as it did before.
const launcherAltScreenEnv = "STAR_LAUNCHER_ALT_SCREEN"

// altScreenMode is the beginning of the DEC private modes that switch between
// the normal and the alternate screen buffer: the final byte says whether to
// enter or leave. It is spelled as a prefix on purpose, so the contract gate
// can tell a filter that removes the sequence from a program that writes one.
const altScreenMode = "\x1b[?1049"

// launcherScreenWriter is the renderer's output while the launcher owns the
// alternate screen. It forwards every byte unchanged except the renderer's
// first entry into that screen.
//
// A second entry is not harmless, even though xterm clears the buffer on
// every entry. Windows Terminal builds a new alternate buffer for a repeated
// request and takes its size from the viewport at launch
// (microsoft/terminal#20820), so after the window has been resized the core
// paints a current-size frame into a launch-size buffer: the frame is clipped,
// the cells outside it keep the splash, and only a later repaint at the right
// size puts them right. Some terminals clear on the way in instead, which
// wipes the splash in the middle of the handoff.
//
// The launcher entered the screen once and its first frame cleared it; the
// core inherits that screen. Dropping the bytes changes nothing the renderer
// believes: fullscreen rendering and the inherited-screen erase come from the
// view, not from the sequence.
//
// Leaves are forwarded, and so is the enter that follows one. Suspending the
// program (ctrl+z) closes the renderer, which leaves the screen so the shell
// is visible, and starting it again enters it: both are genuine screen changes
// the user asked for. Only the enter that happens before anything was left is
// the redundant one. The launcher restores the terminal after the core exits
// in every case, including a core that was killed before it could clean up.
//
// It implements term.File, which is how Bubble Tea recognises a terminal
// output and keeps asking it for the window size and the color profile. A
// plain io.Writer would make the program fall back to 80x24 and a weaker
// color profile.
type launcherScreenWriter struct {
	out  io.Writer
	held []byte
	// left is set once a leave went through, so the enter after a
	// suspend/resume cycle is not mistaken for the handoff's entry.
	left bool
}

var _ term.File = (*launcherScreenWriter)(nil)

func (w *launcherScreenWriter) Read(p []byte) (int, error) {
	if r, ok := w.out.(io.Reader); ok {
		return r.Read(p)
	}
	return 0, io.EOF
}

// Write forwards p, dropping the renderer's first entry into the alternate
// screen. A sequence split across writes is held back until its last byte
// arrives, so a renderer that flushes mid-sequence cannot slip one through.
func (w *launcherScreenWriter) Write(p []byte) (int, error) {
	data := p
	if len(w.held) > 0 {
		data = append(w.held, p...)
		w.held = nil
	}

	kept := make([]byte, 0, len(data))
	for i := 0; i < len(data); i++ {
		rest := data[i:]
		if rest[0] == altScreenMode[0] {
			switch {
			case isAltScreenMode(rest):
				if rest[len(altScreenMode)] == 'l' {
					w.left = true
				}
				// Drop the redundant entry, and only that: the renderer has
				// not left the screen, so this is the handoff's second request
				// for a screen the launcher already opened.
				if rest[len(altScreenMode)] == 'h' && !w.left {
					// Skip the whole sequence; the loop advances past its last
					// byte as well.
					i += len(altScreenMode)
					continue
				}
				// Forward a leave, and the enter that follows one, below.
			case isAltScreenPrefix(rest):
				// The rest of the sequence is in the next write.
				w.held = append(w.held, rest...)
				i = len(data)
				continue
			}
		}
		kept = append(kept, data[i])
	}
	if len(kept) == 0 {
		return len(p), nil
	}
	_, err := w.out.Write(kept)
	return len(p), err
}

// Close is part of term.File. Bubble Tea never closes the program's output;
// forwarding it keeps the wrapper a faithful view of the file it wraps.
func (w *launcherScreenWriter) Close() error {
	if c, ok := w.out.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

func (w *launcherScreenWriter) Fd() uintptr {
	if f, ok := w.out.(interface{ Fd() uintptr }); ok {
		return f.Fd()
	}
	return ^uintptr(0)
}

// isAltScreenMode reports whether data begins with a complete alternate-screen
// mode change.
func isAltScreenMode(data []byte) bool {
	if len(data) < len(altScreenMode)+1 || string(data[:len(altScreenMode)]) != altScreenMode {
		return false
	}
	switch data[len(altScreenMode)] {
	case 'h', 'l':
		return true
	}
	return false
}

// isAltScreenPrefix reports whether data may be the beginning of an
// alternate-screen mode change whose last byte has not arrived yet.
func isAltScreenPrefix(data []byte) bool {
	return len(data) < len(altScreenMode)+1 && strings.HasPrefix(altScreenMode, string(data))
}

// rendererOutput is where the renderer writes. When the launcher owns the
// alternate screen the redundant mode changes are dropped; a direct launch
// keeps stdout and its own screen behaviour. Both paths rewrite bare line
// feeds to cursor-down moves so a terminal or ConPTY that maps LF to CRLF
// cannot shift the cursor into column 0.
func rendererOutput(h *launcherHandshake) io.Writer {
	if h == nil || !h.ownsScreen() {
		return &newlineSafeWriter{out: os.Stdout}
	}
	return &newlineSafeWriter{out: &launcherScreenWriter{out: os.Stdout}}
}
