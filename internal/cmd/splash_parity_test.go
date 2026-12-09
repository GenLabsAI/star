package cmd

import (
	"path/filepath"
	"testing"

	"github.com/charmbracelet/crush/internal/splashguard"
	"github.com/stretchr/testify/require"
)

// The launcher and the core both write the handoff reset, and either binary can
// be older than the other after an in-place update: a new core runs behind a
// launcher from any earlier release, and a new launcher can start an old core.
// The two constants are maintained in different languages, so this is the only
// thing that keeps them from drifting apart.
func TestHandoffResetMatchesTheLauncher(t *testing.T) {
	t.Parallel()

	root, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)

	want, err := splashguard.RustByteConst(root, "HANDOFF")
	require.NoError(t, err)

	require.Equal(t, handoffResetSeq, want,
		"the launcher and the core must hand the terminal over in the same state")
}
