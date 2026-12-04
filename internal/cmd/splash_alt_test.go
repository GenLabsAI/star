package cmd

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"
)

// Ctrl+C while the splash is still up must leave. Dropping it made the splash
// eat a press the quit dialog never saw, so quitting took an extra press.
func TestSplashModelQuitsOnCtrlC(t *testing.T) {
	t.Parallel()

	m := newSplashModel(nil, "", false)
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	require.NotNil(t, cmd, "ctrl+c on the splash must quit")
	require.IsType(t, tea.QuitMsg{}, cmd())
}

// An interrupt ends the launch instead of waiting for a handoff that will
// never come, which is what left the process parked on the splash.
func TestLauncherHandshakeAwaitReleaseHonorsCancellation(t *testing.T) {
	t.Parallel()

	h := &launcherHandshake{
		active:      true,
		releasePath: filepath.Join(t.TempDir(), "star-release-test"),
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, h.awaitRelease(ctx), context.Canceled)
}

// The core declares a fullscreen view from its very first frame, whether a
// launcher started it or not. That is what puts the renderer in
// absolute-addressing mode before it paints, instead of inline mode anchored to
// a cursor the core never placed.
func TestSplashModelAlwaysDeclaresAltScreen(t *testing.T) {
	t.Parallel()

	m := newSplashModel(nil, "", false)
	require.True(t, m.View().AltScreen, "a directly launched core owns the alt screen")

	// A launcher-driven launch is no different: the core declares its own
	// fullscreen view there too. Making this conditional on who started the
	// core is the bug this file exists to keep out.
	m.handshake = &launcherHandshake{active: true}
	require.True(t, m.View().AltScreen,
		"a launcher-driven core must declare a fullscreen view too")
}

// The renderer starts only when the workspace is ready, so the launcher's last
// frame stays on screen instead of a blank one for as long as initializing
// takes. Moving program.Run back above this gate would bring the blank screen
// back without failing anything else, so the gate itself is what is tested.
func TestAwaitWorkspace(t *testing.T) {
	t.Parallel()

	ready := make(chan splashReadyMsg, 1)
	done := make(chan splashReadyMsg, 1)
	go func() {
		first, err := awaitWorkspace(t.Context(), ready)
		require.NoError(t, err)
		done <- first
	}()

	select {
	case <-done:
		t.Fatal("the renderer must not start before the workspace is ready")
	case <-time.After(20 * time.Millisecond):
	}

	ready <- splashReadyMsg{}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("awaitWorkspace never returned once the workspace was ready")
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := awaitWorkspace(ctx, make(chan splashReadyMsg))
	require.ErrorIs(t, err, context.Canceled)
}

// The handoff resets every mode a previous program may have left set, and
// nothing else. The screen belongs to the splash until the core's renderer
// clears it and composes its first frame; leaving it here would show the shell
// while the core starts, and a leave/enter pair is what lets a terminal restore
// a stale buffer over a live screen.
func TestHandoffResetLeavesTheScreenAlone(t *testing.T) {
	t.Parallel()

	require.NotContains(t, handoffResetSeq, "\x1b[?1049h",
		"the handoff must not enter the alternate screen")
	require.NotContains(t, handoffResetSeq, "\x1b[?1049l",
		"the handoff must leave the screen to the splash and the core's renderer")

	for _, painting := range []string{
		"\x1b[2J", "\x1b[H", "\x1b[1;1H", "\x1b[?25h", "\x1b[?25l",
	} {
		require.NotContains(t, handoffResetSeq, painting,
			"the handoff must paint nothing and move no cursor")
	}

	for _, reset := range []string{
		"\x1b[0m",                                                  // default SGR
		"\x1b[r",                                                   // default scroll region
		"\x1b[?1000l", "\x1b[?1002l", "\x1b[?1003l", "\x1b[?1006l", // mouse off
		"\x1b[?1004l", // focus reporting off
		"\x1b[?2004l", // bracketed paste off
	} {
		require.Contains(t, handoffResetSeq, reset,
			"the handoff reset is missing %q", reset)
	}

	// The kitty keyboard stack is state, not a mode: the renderer pushes and
	// pops its own level, and popping one here would take away a level a
	// program the user suspended before the launch had pushed.
	require.NotContains(t, handoffResetSeq, "\x1b[<u")
	require.NotContains(t, handoffResetSeq, "\x1b[>1u")
}

// An interrupted launch is the one case where nobody else will restore the
// terminal, so that path leaves the alternate screen and shows the cursor.
func TestInterruptRestoreLeavesTheAltScreen(t *testing.T) {
	t.Parallel()

	require.Equal(t, 1, strings.Count(restoreTerminalSeq, "\x1b[?1049l"),
		"an interrupted launch must leave the alternate screen exactly once")
	require.NotContains(t, restoreTerminalSeq, "\x1b[?1049h",
		"restoring the terminal must not enter a screen")
	require.Contains(t, restoreTerminalSeq, "\x1b[?25h",
		"restoring the terminal must show the cursor")
	require.Contains(t, restoreTerminalSeq, handoffResetSeq,
		"both paths must reset the same modes")
}
