package cmd

import (
	"bytes"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// The core draws on the screen the launcher already opened. Asking for it a
// second time makes Windows Terminal rebuild it at the launch size
// (microsoft/terminal#20820), which is the clipped, stale frame users see
// under the splash, and makes xterm clear it mid-handoff.
func TestRendererOutputDropsTheHandoffAltScreenEntry(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	w := &launcherScreenWriter{out: &out}

	_, err := w.Write([]byte("\x1b[?1049h\x1b[2Jhello\x1b[?1049lworld"))
	require.NoError(t, err)
	require.Equal(t, "\x1b[2Jhello\x1b[?1049lworld", out.String())
}

// Asking twice before anything was left is still the same redundant entry:
// the renderer believes it is not on the screen, so every entry in that state
// is a request for a screen the launcher already opened.
func TestRendererOutputDropsEveryEntryBeforeALeave(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	w := &launcherScreenWriter{out: &out}

	for _, part := range []string{"\x1b[?1049h", "\x1b[?1049h", "frame"} {
		_, err := w.Write([]byte(part))
		require.NoError(t, err)
	}
	require.Equal(t, "frame", out.String())
}

// Suspending (ctrl+z) closes the renderer, which leaves the screen so the
// shell is visible, and resuming enters it again. Both must reach the
// terminal; only the entry before anything was left is redundant.
func TestRendererOutputForwardsALeaveAndTheEnterAfterIt(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	w := &launcherScreenWriter{out: &out}

	for _, part := range []string{"\x1b[?1049h", "frame", "\x1b[?1049l", "shell", "\x1b[?1049h", "frame"} {
		_, err := w.Write([]byte(part))
		require.NoError(t, err)
	}
	require.Equal(t, "frame\x1b[?1049lshell\x1b[?1049hframe", out.String())
}

// The renderer writes its mode changes through a buffered writer that may
// flush in the middle of a sequence; none of it may slip through.
func TestRendererOutputDropsASplitAltScreenEntry(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	w := &launcherScreenWriter{out: &out}

	for _, part := range []string{"before\x1b[", "?10", "49", "h", "after"} {
		_, err := w.Write([]byte(part))
		require.NoError(t, err)
	}
	require.Equal(t, "beforeafter", out.String())
}

// Everything that is not a whole alternate-screen mode change is forwarded
// unchanged, including other escapes and a partial escape that turns out to
// be something else.
func TestRendererOutputForwardsOtherEscapes(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	w := &launcherScreenWriter{out: &out}

	_, err := w.Write([]byte("x\x1b[?25ly\x1b[?2026h\x1b[?104"))
	require.NoError(t, err)
	_, err = w.Write([]byte("9xz"))
	require.NoError(t, err)

	require.Equal(t, "x\x1b[?25ly\x1b[?2026h\x1b[?1049xz", out.String())
}

// A direct launch never had a launcher to inherit a screen from, so it keeps
// stdout and takes the screen itself as it always did. Old launchers do not
// set the variable, and the core must keep working with them. Both paths wrap
// the output so bare line feeds become cursor-down moves.
func TestRendererOutputUsesTheFilterOnlyForALauncherOwnedScreen(t *testing.T) {
	t.Parallel()

	direct := rendererOutput(nil)
	require.IsType(t, &newlineSafeWriter{}, direct)
	require.IsType(t, os.Stdout, direct.(*newlineSafeWriter).out)

	for _, h := range []*launcherHandshake{
		{},
		{active: true},
		{altScreen: true},
	} {
		w := rendererOutput(h)
		require.IsType(t, &newlineSafeWriter{}, w)
		require.IsType(t, os.Stdout, w.(*newlineSafeWriter).out)
	}

	launcher := rendererOutput(&launcherHandshake{active: true, altScreen: true})
	require.IsType(t, &newlineSafeWriter{}, launcher)
	require.IsType(t, &launcherScreenWriter{}, launcher.(*newlineSafeWriter).out)
}

func TestLauncherHandshakeReadsTheScreenOwnership(t *testing.T) {
	t.Setenv("STAR_LAUNCHER_HANDSHAKE", "1")
	t.Setenv("STAR_LAUNCHER_PID", "4242")

	t.Setenv(launcherAltScreenEnv, "1")
	owned := newLauncherHandshake()
	require.True(t, owned.active)
	require.True(t, owned.ownsScreen())

	// A one-shot launch from a new launcher, and one from a launcher that
	// predates the variable.
	t.Setenv(launcherAltScreenEnv, "0")
	require.False(t, newLauncherHandshake().ownsScreen())
	t.Setenv(launcherAltScreenEnv, "")
	require.False(t, newLauncherHandshake().ownsScreen())

	// The claim is only meaningful with a launcher to hand the screen back.
	t.Setenv("STAR_LAUNCHER_HANDSHAKE", "")
	t.Setenv(launcherAltScreenEnv, "1")
	require.False(t, newLauncherHandshake().ownsScreen())
}
