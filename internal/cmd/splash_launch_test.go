package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The launch order is the fix for the blank screen: the renderer must not start
// until the workspace exists, because starting it sooner clears the launcher's
// last frame and shows nothing for as long as initialization takes.
func TestLaunchUIWaitsForTheWorkspace(t *testing.T) {
	t.Parallel()

	splash := newSplashModel(nil, "", false)
	splash.handshake = &launcherHandshake{} // no launcher: nothing to release

	ready := make(chan splashReadyMsg)
	started := make(chan splashReadyMsg, 1)
	done := make(chan error, 1)
	go func() {
		done <- launchUI(t.Context(), splash, ready, func() {}, func(first splashReadyMsg) error {
			started <- first
			return nil
		})
	}()

	select {
	case <-started:
		t.Fatal("the renderer started before the workspace was ready")
	case <-time.After(20 * time.Millisecond):
	}

	want := splashReadyMsg{}
	ready <- want
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("launchUI never returned after the workspace was ready")
	}
	require.Equal(t, want, <-started, "the renderer must start with the model that was waited for")
}

// The mode reset is what keeps the splash's pen and scroll region out of the
// UI's first frame. It has to happen after the launcher releases the terminal
// and before the renderer starts. Dropping it left the UI coloured by the
// splash, and no test noticed because every launch test ran without a launcher.
func TestLaunchUIResetsTheModesBeforeTheRenderer(t *testing.T) {
	splash := newSplashModel(nil, "", false)
	release := filepath.Join(t.TempDir(), "release")
	require.NoError(t, touchFile(release))
	splash.handshake = &launcherHandshake{active: true, releasePath: release}

	var out bytes.Buffer
	restoreStdout := captureStdout(t, &out)

	ready := make(chan splashReadyMsg, 1)
	ready <- splashReadyMsg{}

	var beforeRenderer string
	err := launchUI(t.Context(), splash, ready, func() {}, func(splashReadyMsg) error {
		data, readErr := os.ReadFile(os.Stdout.Name())
		require.NoError(t, readErr)
		beforeRenderer = string(data)
		return nil
	})
	restoreStdout()

	require.NoError(t, err)
	require.Contains(t, beforeRenderer, handoffResetSeq,
		"the renderer must start only after the terminal modes are reset")
}

// An interrupt while the workspace initializes ends the launch before the
// renderer has touched the terminal.
func TestLaunchUIInterruptedBeforeTheWorkspace(t *testing.T) {
	t.Parallel()

	splash := newSplashModel(nil, "", false)
	splash.handshake = &launcherHandshake{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	started := false
	err := launchUI(ctx, splash, make(chan splashReadyMsg), func() {}, func(splashReadyMsg) error {
		started = true
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, started, "an interrupted launch must not start the renderer")
}

// An interrupt during the splash is the one case where nobody else restores the
// terminal: the launcher installs no signal handler and is already gone, so
// the core has to leave the alternate screen itself.
func TestLaunchUIInterruptedDuringTheSplashRestoresTheTerminal(t *testing.T) {
	splash := newSplashModel(nil, "", false)
	splash.handshake = &launcherHandshake{
		active:      true,
		releasePath: filepath.Join(t.TempDir(), "release-that-never-comes"),
	}

	var out bytes.Buffer
	restoreStdout := captureStdout(t, &out)
	t.Cleanup(restoreStdout)

	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	started := false
	err := launchUI(ctx, splash, make(chan splashReadyMsg), func() {}, func(splashReadyMsg) error {
		started = true
		return nil
	})
	restoreStdout()

	require.ErrorIs(t, err, context.Canceled)
	require.False(t, started)
	require.Contains(t, out.String(), "\x1b[?1049l",
		"an interrupt during the splash must leave the alternate screen")
}

// captureStdout points os.Stdout at a temporary file for the duration of a
// test and returns a func that restores it and hands back what was written.
// Stdout is process-wide, so callers must not run in parallel.
func captureStdout(t *testing.T, out *bytes.Buffer) func() {
	t.Helper()

	old := os.Stdout
	f, err := os.CreateTemp(t.TempDir(), "stdout")
	require.NoError(t, err)
	os.Stdout = f

	var once sync.Once
	return func() {
		once.Do(func() {
			os.Stdout = old
			require.NoError(t, f.Close())
			data, err := os.ReadFile(f.Name())
			require.NoError(t, err)
			out.Write(data)
		})
	}
}
