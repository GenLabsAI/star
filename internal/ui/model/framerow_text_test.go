package model

import (
	"testing"

	"github.com/charmbracelet/crush/internal/ui/chat"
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
// until a full redraw. Frame rows must replace it with a plain space, and must
// leave the user's own emoji selectors alone.
func TestFrameRowsReplaceCodespanPadding(t *testing.T) {
	t.Parallel()

	row := "run " + styles.CodespanPadding + "go build" + styles.CodespanPadding + " ❤\ufe0f now"
	canvas := uv.NewScreenBuffer(40, 1)
	uv.NewStyledString(row).Draw(canvas, canvas.Bounds())

	var cache frameRowCache
	got := cache.render(canvas, uv.NewScreenBuffer(40, 1))

	require.NotContains(t, got, styles.CodespanPadding, "the sentinel must not reach the terminal")
	require.Equal(t, "run  go build  ❤\ufe0f now", got)
	require.Equal(t, ansi.StringWidth("run  go build  ❤\ufe0f now"), ansi.StringWidth(got))
}

// The markdown path is the one that puts the sentinel on screen: an assistant
// message with inline code must reach the terminal without it, while the cells
// keep it so list.HighlightContent still copies back backticks.
func TestViewStripsCodespanSentinelButKeepsItInCells(t *testing.T) {
	t.Parallel()

	u := newFrameTestUI(t)
	u.header = newHeader(u.com)
	u.width, u.height = 100, 30
	u.updateLayoutAndSize()
	u.chat.SetMessages(chat.NewAssistantMessageItem(u.com.Styles,
		assistantMessage("run `go build ./...` now", true)))

	content := u.View().Content
	require.NotContains(t, content, styles.CodespanPadding)
	require.NotContains(t, content, "\u00a0", "no part of the sentinel may reach the terminal")
	require.Contains(t, ansi.Strip(content), "run  go build ./...  now")

	found := false
	for _, line := range u.prevCanvas.Lines {
		for _, cell := range line {
			if cell.Content == styles.CodespanPadding {
				found = true
			}
		}
	}
	require.True(t, found, "the cell buffer must keep the sentinel for selection copies")
}
