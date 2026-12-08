package model

import (
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

// Glamour pads inline code with U+00A0 U+FE0E. Terminals disagree about that
// cluster: some move the cursor backwards over the row it is on, which drops
// the cells that follow. The frame then no longer matches the screen, so later
// incremental repaints keep stale cells and the UI looks shifted until a full
// redraw. Frame rows must therefore carry only characters with one possible
// width.
func TestFrameRowsDropUnstableZeroWidthMarks(t *testing.T) {
	t.Parallel()

	const row = "run \u00a0\ufe0ego build\u00a0\ufe0e now"
	canvas := uv.NewScreenBuffer(40, 1)
	uv.NewStyledString(row).Draw(canvas, canvas.Bounds())

	var cache frameRowCache
	got := cache.render(canvas, uv.NewScreenBuffer(40, 1))

	require.NotContains(t, got, "\u00a0", "a no-break space must not reach the terminal")
	require.NotContains(t, got, "\ufe0e", "a variation selector must not reach the terminal")
	want := "run  go build  now"
	require.Equal(t, want, got, "the row must keep the cells it had, with stable characters")
	require.Equal(t, ansi.StringWidth(want), ansi.StringWidth(got))
}

// Rows without those code points must come through untouched, including their
// styling, so the fix cannot change how ordinary frames look.
func TestFrameRowsKeepOrdinaryText(t *testing.T) {
	t.Parallel()

	canvas := uv.NewScreenBuffer(20, 1)
	uv.NewStyledString("plain text").Draw(canvas, canvas.Bounds())

	var cache frameRowCache
	got := cache.render(canvas, uv.NewScreenBuffer(20, 1))

	require.Equal(t, "plain text", ansi.Strip(got))
	require.Equal(t, "plain text", got)
}
