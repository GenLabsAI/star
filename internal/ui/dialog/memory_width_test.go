package dialog

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMemoryDialogUsesTheWidth pins the shape of the fix: a note should use
// most of a wide terminal, still fit an 80-column one, and clamp rather than
// break on a tiny one.
func TestMemoryDialogUsesTheWidth(t *testing.T) {
	t.Parallel()

	require.Equal(t, 160, memoryDialogWidth(170, 2), "a wide terminal gives the note most of its width")
	require.Equal(t, 70, memoryDialogWidth(80, 2), "80 columns still fits inside the terminal")
	require.Equal(t, memoryDialogMinWidth, memoryDialogWidth(40, 2), "a tiny terminal clamps to the minimum")
}
