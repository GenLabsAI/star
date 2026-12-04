package cmd

import "context"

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

// launchUI runs the terminal side of a launch in the only order that keeps the
// screen consistent:
//
//  1. wait for the launcher to release the terminal, which it does when the
//     splash animation is over,
//  2. wait for the workspace to exist, so the launcher's last frame stays on
//     screen until the UI can replace it,
//  3. reset every mode the launcher or a program before it may have left set,
//     so the first frame of the UI is not coloured, scrolled or addressed
//     relative to state this process never set,
//  4. start the renderer.
//
// Each of those was, at some point, the missing step: skipping 2 shows a blank
// screen for as long as initialization takes, skipping 3 draws the UI with the
// splash's pen and scroll region, and doing either before 1 races the splash
// for the terminal. The order is the fix, and reading a cobra RunE cannot show
// that it holds, so it lives here and the renderer is a callback the tests
// drive.
func launchUI(
	ctx context.Context,
	splash *splashModel,
	ready <-chan splashReadyMsg,
	restoreStderr func(),
	run func(splashReadyMsg) error,
) error {
	if err := splash.handshake.awaitRelease(ctx); err != nil {
		// An interrupt during the splash ends the launch.
		splash.abortLaunch(restoreStderr)
		return err
	}

	first, err := awaitWorkspace(ctx, ready)
	if err != nil {
		// An interrupt while the workspace initializes.
		splash.abortLaunch(restoreStderr)
		return err
	}

	// The launcher is done writing and the model exists: from here the screen
	// belongs to this process's renderer.
	if splash.handshake.active {
		resetTerminalModes()
	}

	return run(first)
}
