package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// handoffResetSeq is the mode state one program hands another over in: default
// SGR and scroll region, mouse tracking, focus reporting and bracketed paste
// off.
//
// The Rust launcher writes the same sequence before it releases the core (see
// `launcher/src/term.rs`). Both sides write it because either binary can be
// older than the other after an in-place update: neither may assume what the
// other left behind. A pen left set by the splash would colour the first frame
// of the UI, because the renderer tracks the pen it has written and skips a
// change to the state it assumes; a scroll region left set by a previous
// program would move every row the renderer scrolls.
//
// It deliberately does not touch the alternate screen, the cursor or a cell.
// The core draws on the screen the launcher already opened and clears it with
// its own renderer. Leaving that screen here would show the shell while the
// core starts, and a leave/enter pair is the pattern that lets a terminal
// restore a stale buffer over a live screen.
//
// It also leaves the kitty keyboard stack alone. The renderer pushes and pops
// its own level; popping one here would take away a level a program the user
// suspended before the launch (an editor, a pager) had pushed. That is state,
// not a mode, and it is not ours to pop.
const handoffResetSeq = "\x1b[0m\x1b[r" +
	"\x1b[?1000l\x1b[?1002l\x1b[?1003l\x1b[?1006l" +
	"\x1b[?1004l\x1b[?2004l"

// resetTerminalModes writes handoffResetSeq. It runs before Bubble Tea takes
// the terminal, and writes no cells of its own: the renderer clears what it
// inherited and composes its first frame from an empty model.
func resetTerminalModes() {
	fmt.Fprint(os.Stdout, handoffResetSeq)
}

// restoreTerminalSeq also leaves the alternate screen and shows the cursor.
//
// It is for the case where nobody else is going to restore the terminal: an
// interrupt during the splash, before the launcher or Bubble Tea could hand it
// back. A normal handoff must not use it (see handoffResetSeq).
const restoreTerminalSeq = "\x1b[?1049l\x1b[?25h" + handoffResetSeq

// restoreTerminal hands the terminal back after a launch we interrupted
// ourselves, so the user is not stranded on the splash with no cursor.
func restoreTerminal() {
	fmt.Fprint(os.Stdout, restoreTerminalSeq)
}

// launcherHandshake coordinates with the Rust launcher (star binary) so
// that Bubble Tea never writes to the terminal while the launcher is still
// painting the splash on it. It uses sentinel files in the OS temp directory
// as a cross-platform IPC mechanism.
type launcherHandshake struct {
	// active is true for the whole launch: a launcher started this core and
	// will restore the terminal after it exits. It never changes.
	active bool
	// rendered is true once the core has told the launcher it is drawing, so
	// the launcher can stop waiting and leave.
	rendered     bool
	readyPath    string
	releasePath  string
	renderedPath string
}

func newLauncherHandshake() *launcherHandshake {
	if os.Getenv("STAR_LAUNCHER_HANDSHAKE") != "1" {
		return &launcherHandshake{}
	}
	pid := os.Getenv("STAR_LAUNCHER_PID")
	if pid == "" {
		return &launcherHandshake{}
	}
	dir := os.TempDir()
	return &launcherHandshake{
		active:       true,
		readyPath:    filepath.Join(dir, "star-ready-"+pid),
		releasePath:  filepath.Join(dir, "star-release-"+pid),
		renderedPath: filepath.Join(dir, "star-rendered-"+pid),
	}
}

func touchFile(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	return f.Close()
}

// waitForFile blocks until the launcher creates the sentinel file, or ctx is
// done. It never times out on its own: proceeding to render Bubble Tea before
// the launcher released the terminal breaks the terminal state. Cancellation
// is different — an interrupt means nobody is going to hand anything over, so
// waiting would only hang the process on the splash.
func waitForFile(ctx context.Context, path string) error {
	// Poll fast: the core starts drawing the instant this returns, so every
	// millisecond here is a millisecond the finished splash sits on screen
	// after the core could have replaced it.
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(path); err == nil {
			_ = os.Remove(path)
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// awaitWorkspace blocks until the workspace model exists or the launch is
// cancelled. The renderer must not start before it returns: the launcher has
// handed the terminal over, but its last splash frame is on screen, and a
// renderer started now would clear it and leave a blank screen for as long as
// initializing takes. It returns ctx.Err() when the context is cancelled
// first, which is how a Ctrl+C during initialization ends the launch.
func awaitWorkspace(ctx context.Context, ready <-chan splashReadyMsg) (splashReadyMsg, error) {
	select {
	case first := <-ready:
		return first, nil
	case <-ctx.Done():
		return splashReadyMsg{}, ctx.Err()
	}
}

// signalReady tells the launcher that the core is alive and initializing.
// It must be called before awaitRelease, and before Bubble Tea is started, so
// the launcher can keep owning the terminal until it hands it over.
func (h *launcherHandshake) signalReady() error {
	if !h.active {
		return nil
	}
	if err := touchFile(h.readyPath); err != nil {
		return fmt.Errorf("notify launcher: %w", err)
	}
	return nil
}

// awaitRelease blocks until the launcher has stopped animating and given up
// ownership of the terminal. It must be called before tea.NewProgram/Run so
// bubbletea never writes to the terminal while the launcher still owns it.
// It returns ctx.Err() when the context is cancelled first, which is how a
// Ctrl+C pressed while the splash is up ends the launch instead of being
// swallowed.
func (h *launcherHandshake) awaitRelease(ctx context.Context) error {
	if !h.active {
		return nil
	}
	return waitForFile(ctx, h.releasePath)
}

// notifyRendered tells the launcher that the core is drawing, so the launcher
// process can finally exit. Safe to call multiple times; only the first call
// has any effect. It does not clear active: a launcher is still the reason the
// core owns this terminal until the process exits.
func (h *launcherHandshake) notifyRendered() {
	if !h.active || h.rendered {
		return
	}
	h.rendered = true
	_ = touchFile(h.renderedPath)
}
