package dialog

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/help"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/memory"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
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

// TestMemoryDialogFitsEightyColumns opens a note at the width an 80-column
// terminal gets, so the widened dialog is known to render inside it rather
// than only being known by arithmetic.
func TestMemoryDialogFitsEightyColumns(t *testing.T) {
	t.Parallel()

	s := styles.CharmtonePantera()
	m := &Memory{com: &common.Common{Styles: &s}, width: memoryDialogWidth(80, 2)}
	m.help = help.New()
	m.help.Styles = s.DialogHelpStyles()
	m.items = []memory.Item{{
		Name:    "test-commands",
		Scope:   memory.ScopeRepo,
		Summary: "Never run go test ./... here.",
	}}
	m.detail = true
	m.body = []string{
		"Never run go test ./... here: the Go linker starts one",
		"process per package, about 1 GB each, and it freezes the box.",
		"Run one package at a time with -count=1.",
	}

	content := m.dialogContent()
	require.Contains(t, content, "about 1 GB each")
	for _, line := range strings.Split(content, "\n") {
		require.LessOrEqual(t, lipgloss.Width(line), m.width, "line wider than the dialog: %q", line)
	}
}
