package cmd

import (
	"io"

	"github.com/charmbracelet/x/term"
)

// newlineSafeWriter makes the renderer's cursor movement independent of how
// the terminal handles a bare line feed.
//
// Ultraviolet moves the cursor down one to three rows in fullscreen mode by
// writing "\n". It assumes those moves keep the cursor in the same column,
// which is true for Windows Terminal and most VT terminals. Windows conhost
// and the ConPTY output path can translate "\n" to "\r\n" unless
// DISABLE_NEWLINE_AUTO_RETURN is set. A program that cannot set that mode
// (an old core, a pty or a console pipe) then gets a cursor in column 0, and
// the relative left moves that follow are measured from the wrong column.
// Rows shift left and old cells stay on screen.
//
// Rewriting every bare line feed outside an escape string to an index (IND)
// sequence removes that dependency. Like a line feed in a VT terminal with
// newline mode off, IND keeps the column and scrolls when the cursor is on
// the bottom margin. A cursor-down sequence (CUD) would keep the column too,
// but it does not scroll: Ultraviolet also writes bare line feeds inside a
// scrolling region to scroll it, and CUD there leaves the old rows in place
// and the new rows missing. A CRLF pair is left alone because it already
// names both movements.
//
// The writer implements term.File so Bubble Tea still detects a terminal and
// keeps its size, color profile and Windows console mode handling.
type newlineSafeWriter struct {
	out    io.Writer
	state  escapeState
	lastCR bool
}

var _ term.File = (*newlineSafeWriter)(nil)

type escapeState uint8

const (
	escGround escapeState = iota
	escEsc
	escCSI
	escOSC
	escOSCEsc
	escString
	escStringEsc
)

func (w *newlineSafeWriter) Read(p []byte) (int, error) {
	if r, ok := w.out.(io.Reader); ok {
		return r.Read(p)
	}
	return 0, io.EOF
}

func (w *newlineSafeWriter) Close() error {
	if c, ok := w.out.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

func (w *newlineSafeWriter) Fd() uintptr {
	if f, ok := w.out.(interface{ Fd() uintptr }); ok {
		return f.Fd()
	}
	return ^uintptr(0)
}

// Write forwards p with each bare line feed rewritten to an index (IND)
// sequence. Line feeds inside CSI, OSC, DCS, APC, PM and SOS sequences are
// data and pass through unchanged.
func (w *newlineSafeWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}

	out := make([]byte, 0, len(p)+8)
	for i := 0; i < len(p); i++ {
		b := p[i]
		switch w.state {
		case escGround:
			switch b {
			case 0x1b:
				w.state = escEsc
				w.lastCR = false
				out = append(out, b)
			case '\n':
				if w.lastCR {
					w.lastCR = false
					out = append(out, b)
					continue
				}
				n := 1
				for i+1 < len(p) && p[i+1] == '\n' {
					i++
					n++
				}
				for range n {
					out = append(out, '\x1b', 'D')
				}
			case '\r':
				w.lastCR = true
				out = append(out, b)
			default:
				w.lastCR = false
				out = append(out, b)
			}
		case escEsc:
			out = append(out, b)
			switch b {
			case '[':
				w.state = escCSI
			case ']':
				w.state = escOSC
			case 'P', '_', '^', 'X':
				w.state = escString
			default:
				w.state = escGround
			}
		case escCSI:
			out = append(out, b)
			if b >= 0x40 && b <= 0x7e {
				w.state = escGround
			}
		case escOSC:
			out = append(out, b)
			switch b {
			case 0x07:
				w.state = escGround
			case 0x1b:
				w.state = escOSCEsc
			}
		case escOSCEsc:
			out = append(out, b)
			switch b {
			case '\\':
				w.state = escGround
			case 0x07:
				w.state = escGround
			case 0x1b:
				w.state = escOSCEsc
			default:
				w.state = escOSC
			}
		case escString:
			out = append(out, b)
			if b == 0x1b {
				w.state = escStringEsc
			}
		case escStringEsc:
			out = append(out, b)
			switch b {
			case '\\':
				w.state = escGround
			case 0x1b:
				w.state = escStringEsc
			default:
				w.state = escString
			}
		}
	}

	n, err := w.out.Write(out)
	if err == nil && n != len(out) {
		err = io.ErrShortWrite
	}
	return len(p), err
}
