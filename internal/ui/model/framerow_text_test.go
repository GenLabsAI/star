package model

import (
	"testing"

	"github.com/charmbracelet/crush/internal/ui/styles"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

// Inline code padding is the app's own sentinel (styles.CodespanPadding): a
// no-break space plus a text variation selector. Some terminals take the
// selector for something else and rewind their cursor over the row, which drops
// the cells that follow. The frame then stops matching the screen it descends
// from, so later incremental repaints keep stale cells and the UI looks shifted
// until a full redraw. Frame rows must carry only characters with one possible
// width.
func TestFrameRowsDropUnstableZeroWidthMarks(t *testing.T) {
	t.Parallel()

	row := "run " + styles.CodespanPadding + "go build" + styles.CodespanPadding + " ❤\ufe0f now"
	canvas := uv.NewScreenBuffer(40, 1)
	uv.NewStyledString(row).Draw(canvas, canvas.Bounds())

	var cache frameRowCache
	got := cache.render(canvas, uv.NewScreenBuffer(40, 1))

	require.NotContains(t, got, "\u00a0", "a no-break space must not reach the terminal")
	require.NotContains(t, got, "\ufe0e", "a variation selector must not reach the terminal")
	require.NotContains(t, got, "\ufe0f", "an emoji selector must not reach the terminal")
	require.Equal(t, "run  go build  ❤ now", got, "the row keeps its cells, in stable characters")
	require.Equal(t, ansi.StringWidth("run  go build  ❤ now"), ansi.StringWidth(got))
}

// Rows without those code points must come through untouched, so the fix
// cannot change how ordinary frames look.
func TestFrameRowsKeepOrdinaryText(t *testing.T) {
	t.Parallel()

	canvas := uv.NewScreenBuffer(20, 1)
	uv.NewStyledString("plain text").Draw(canvas, canvas.Bounds())

	var cache frameRowCache
	got := cache.render(canvas, uv.NewScreenBuffer(20, 1))

	require.Equal(t, "plain text", got)
}

// The whole-view path must strip the sentinel from the text it hands the
// terminal while it stays in the cells, where list.HighlightContent looks for
// it to copy inline code back as backticks.
func TestViewStripsSentinelButKeepsItInCells(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.header = newHeader(u.com)
	u.width, u.height = 100, 30
	u.updateLayoutAndSize()
	code := styles.CodespanPadding
	u.chat.SetMessages(&focusableTestItem{testMessageItem: testMessageItem{
		id:   "code",
		text: "run " + code + "go build" + code + " now",
	}})

	content := u.View().Content
	require.NotContains(t, content, "\u00a0")
	require.NotContains(t, content, "\ufe0e")
	require.Contains(t, content, "run  go build  now")

	found := false
	for _, line := range u.prevCanvas.Lines {
		for _, cell := range line {
			if cell.Content == code {
				found = true
			}
		}
	}
	require.True(t, found, "the cell buffer must keep the sentinel for selection copies")
}
