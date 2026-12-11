package chat

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/stretchr/testify/require"
)

// tallImage returns a PNG taller than the thumbnail, with coloured bands so
// the thumbnail is a real picture and not one flat cell.
func tallImage(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	bands := []color.RGBA{
		{R: 30, G: 60, B: 120, A: 0xff},
		{R: 230, G: 180, B: 40, A: 0xff},
		{R: 60, G: 160, B: 90, A: 0xff},
		{R: 200, G: 70, B: 80, A: 0xff},
	}
	bandHeight := max(1, height/len(bands))
	for i, c := range bands {
		top := i * bandHeight
		bottom := min(height, top+bandHeight)
		draw.Draw(img, image.Rect(0, top, width, bottom), &image.Uniform{C: c}, image.Point{}, draw.Src)
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

// viewImageItem returns a finished view call whose result is an image.
func viewImageItem(t *testing.T, pngData []byte) ToolMessageItem {
	t.Helper()
	sty := styles.CharmtonePantera()
	return NewToolMessageItem(&sty, "msg-image", message.ToolCall{
		ID:       "call-image",
		Name:     tools.ViewToolName,
		Input:    `{"file_path":"screenshots/screenshot.png"}`,
		Finished: true,
	}, &message.ToolResult{
		ToolCallID: "call-image",
		MIMEType:   "image/png",
		Data:       base64.StdEncoding.EncodeToString(pngData),
	}, false, "/work")
}

// browserScreenshotItem returns a finished browser screenshot call whose
// result is an image.
func browserScreenshotItem(t *testing.T, pngData []byte) ToolMessageItem {
	t.Helper()
	sty := styles.CharmtonePantera()
	return NewToolMessageItem(&sty, "msg-browser", message.ToolCall{
		ID:       "call-browser",
		Name:     tools.BrowserToolName,
		Input:    `{"action":"screenshot"}`,
		Finished: true,
	}, &message.ToolResult{
		ToolCallID: "call-browser",
		MIMEType:   "image/png",
		Data:       base64.StdEncoding.EncodeToString(pngData),
	}, false, "/work")
}

// useTerminal sets the capabilities an image block reads. The record is
// package level, so these tests run in order and restore it.
func useTerminal(t *testing.T) {
	t.Helper()
	SetImageCapabilities(&common.Capabilities{
		Columns: 170,
		Rows:    50,
		PixelX:  1700,
		PixelY:  1000,
	})
	t.Cleanup(func() {
		SetImageCapabilities(&common.Capabilities{})
	})
}

func plainLines(rendered string) []string {
	return strings.Split(rendered, "\n")
}

// The block is a one-line header plus a thumbnail capped at eight rows, so a
// tall screenshot cannot swallow the screen.
func TestImageBlockThumbnailIsCappedAtEightRows(t *testing.T) {
	useTerminal(t)
	item := viewImageItem(t, tallImage(t, 800, 3000))

	out := item.RawRender(100)
	require.LessOrEqual(t, lipgloss.Height(out), 8,
		"the image block must not take more than 8 rows:\n%s", out)

	header := plainLines(out)[0]
	require.Contains(t, header, "image screenshot.png")
	require.Contains(t, header, "800x3000")
	require.Contains(t, header, "double-click to open")
	require.NotContains(t, header, "space to")
	require.NotContains(t, header, "o to open")
	require.NotContains(t, header, "▶")
	require.NotContains(t, header, "▼")
}

// The block has one look. Neither space nor the old "o" key changes the
// picture, so there is no way to reach a full-size terminal view.
func TestImageBlockHasNoFullSizeView(t *testing.T) {
	useTerminal(t)
	t.Setenv("TMPDIR", t.TempDir())

	var opened string
	openImage = func(path string) error {
		opened = path
		return nil
	}
	t.Cleanup(func() { openImage = defaultOpenImage })

	item := viewImageItem(t, tallImage(t, 800, 3000))
	thumbnail := item.RawRender(100)

	expandable, ok := item.(Expandable)
	require.True(t, ok)
	require.False(t, expandable.ToggleExpanded(), "an image block must not expand")
	require.Equal(t, thumbnail, item.RawRender(100),
		"space must not change the thumbnail")

	handled, cmd := item.(KeyEventHandler).HandleKeyEvent(tea.KeyPressMsg{Code: 'o', Text: "o"})
	require.False(t, handled, `"o" must no longer open an image`)
	require.Nil(t, cmd)
	require.Empty(t, opened)
}

// A repaint drops the cached render; the thumbnail must come back the same.
func TestImageThumbnailSurvivesRepaint(t *testing.T) {
	useTerminal(t)
	item := viewImageItem(t, tallImage(t, 800, 3000))

	thumbnail := item.RawRender(100)
	ClearItemCache(item)
	repainted := item.RawRender(100)

	require.Equal(t, thumbnail, repainted)
	require.Contains(t, plainLines(repainted)[0], "double-click to open")
}

// A double click writes the image at full resolution to a temporary file,
// opens it, and the block reports the path in one line.
func TestImageDoubleClickWritesFullFileAndReportsPath(t *testing.T) {
	useTerminal(t)
	t.Setenv("TMPDIR", t.TempDir())

	pngData := tallImage(t, 64, 128)
	var opened string
	openImage = func(path string) error {
		opened = path
		return nil
	}
	t.Cleanup(func() { openImage = defaultOpenImage })

	item := viewImageItem(t, pngData)
	item.RawRender(100)

	handler, ok := item.(MouseDoubleClickHandler)
	require.True(t, ok, "a view image must handle a double click")
	handled, cmd := handler.HandleDoubleClick(5, 0)
	require.True(t, handled, "a double click must open the image")
	require.NotNil(t, cmd)

	msg, ok := cmd().(ImageOpenResultMsg)
	require.True(t, ok, "the open cmd must report back to the item")
	require.Equal(t, "call-image", msg.ItemID)
	require.Contains(t, msg.Notice, "opened in your browser; the image is at ")
	require.NotEmpty(t, opened)

	path := opened
	require.FileExists(t, path)
	written, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, pngData, written, "the temporary file must hold the full image")

	item.(interface{ SetImageNotice(string) }).SetImageNotice(msg.Notice)
	rendered := item.RawRender(100)
	require.Contains(t, rendered, "opened in your browser")
	require.Contains(t, rendered, filepath.Base(path),
		"the block must say where the file went")
}

// A double click on a browser screenshot opens the picture the same way.
func TestBrowserScreenshotDoubleClickOpens(t *testing.T) {
	useTerminal(t)
	t.Setenv("TMPDIR", t.TempDir())

	var opened string
	openImage = func(path string) error {
		opened = path
		return nil
	}
	t.Cleanup(func() { openImage = defaultOpenImage })

	item := browserScreenshotItem(t, tallImage(t, 32, 64))
	require.Contains(t, plainLines(item.RawRender(100))[0], "double-click to open")

	handled, cmd := item.(MouseDoubleClickHandler).HandleDoubleClick(5, 0)
	require.True(t, handled)
	require.NotNil(t, cmd)

	msg, ok := cmd().(ImageOpenResultMsg)
	require.True(t, ok)
	require.Equal(t, "call-browser", msg.ItemID)
	require.Contains(t, msg.Notice, "opened in your browser")
	require.FileExists(t, opened)
}

// When no browser opens, the block says so plainly and still prints the path.
func TestImageDoubleClickFailurePrintsPath(t *testing.T) {
	useTerminal(t)
	t.Setenv("TMPDIR", t.TempDir())

	openImage = func(string) error { return os.ErrNotExist }
	t.Cleanup(func() { openImage = defaultOpenImage })

	item := viewImageItem(t, tallImage(t, 32, 64))
	item.RawRender(100)

	handled, cmd := item.(MouseDoubleClickHandler).HandleDoubleClick(5, 0)
	require.True(t, handled)
	require.NotNil(t, cmd)
	msg, ok := cmd().(ImageOpenResultMsg)
	require.True(t, ok)
	require.Contains(t, msg.Notice, "no browser to open; the image is at ")

	path := strings.TrimPrefix(msg.Notice, "no browser to open; the image is at ")
	require.FileExists(t, path)
}

// A double click on a view without an image keeps the normal word selection.
func TestDoubleClickOnTextDoesNotOpen(t *testing.T) {
	useTerminal(t)
	sty := styles.CharmtonePantera()
	item := NewToolMessageItem(&sty, "msg-text", message.ToolCall{
		ID:       "call-text",
		Name:     tools.ViewToolName,
		Input:    `{"file_path":"main.go"}`,
		Finished: true,
	}, &message.ToolResult{ToolCallID: "call-text", Content: "package main"}, false, "/work")

	handled, cmd := item.(MouseDoubleClickHandler).HandleDoubleClick(5, 0)
	require.False(t, handled)
	require.Nil(t, cmd)
}

// A terminal without colour cannot paint the picture: the block is the same
// one-line header with the same hint, never a broken frame.
func TestImageBlockNoProtocolShowsOnlyHeader(t *testing.T) {
	useTerminal(t)
	t.Setenv("TERM", "dumb")
	item := viewImageItem(t, tallImage(t, 800, 3000))

	out := item.RawRender(100)
	require.Equal(t, 1, lipgloss.Height(out),
		"without an image protocol only the header may be drawn:\n%s", out)

	header := plainLines(out)[0]
	require.Contains(t, header, "screenshot.png")
	require.Contains(t, header, "double-click to open")

	require.False(t, item.(Expandable).ToggleExpanded())
	require.Equal(t, 1, lipgloss.Height(item.RawRender(100)),
		"the block must not grow without an image protocol")
}

// A very narrow terminal keeps the header on one readable line.
func TestImageHeaderStaysReadableWhenNarrow(t *testing.T) {
	useTerminal(t)
	item := viewImageItem(t, tallImage(t, 800, 3000))

	for _, width := range []int{40, 24, 18} {
		out := item.RawRender(width)
		header := plainLines(out)[0]
		require.LessOrEqual(t, lipgloss.Width(header), cappedMessageWidth(width),
			"width %d header must fit: %q", width, header)
		require.NotContains(t, header, "space to")
		require.NotContains(t, header, "o to open")
	}
}

// An image result does not disappear into a tool group's count.
func TestImageViewKeepsItsOwnRow(t *testing.T) {
	useTerminal(t)
	sty := styles.CharmtonePantera()
	image := viewImageItem(t, tallImage(t, 64, 64))
	other := NewToolMessageItem(&sty, "msg-image", message.ToolCall{
		ID:       "call-other",
		Name:     tools.LSToolName,
		Input:    `{"path":"."}`,
		Finished: true,
	}, &message.ToolResult{ToolCallID: "call-other", Content: "a.go"}, false, "/work")

	items := groupToolItems(&sty, []MessageItem{image, other})
	require.Len(t, items, 2)
	require.Equal(t, "call-image", items[0].ID())
}
