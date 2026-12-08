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

// tallImage returns a PNG taller than the collapsed block, with coloured
// bands so the thumbnail is a real picture and not one flat cell.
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

// The collapsed block is a header plus a thumbnail capped at eight rows, so a
// tall screenshot cannot swallow the screen.
func TestImageBlockCollapsedIsCappedAtEightRows(t *testing.T) {
	useTerminal(t)
	item := viewImageItem(t, tallImage(t, 800, 3000))

	out := item.RawRender(100)
	require.LessOrEqual(t, lipgloss.Height(out), 8,
		"collapsed image block must not take more than 8 rows:\n%s", out)

	header := plainLines(out)[0]
	require.Contains(t, header, "image screenshot.png")
	require.Contains(t, header, "800x3000")
	require.Contains(t, header, "space to expand")
	require.Contains(t, header, "o to open")
	require.Contains(t, header, "▶")
}

// One key expands the selected image to the full drawing and the same key
// collapses it back to the exact layout it had before.
func TestImageBlockExpandsAndCollapsesToSameLayout(t *testing.T) {
	useTerminal(t)
	item := viewImageItem(t, tallImage(t, 800, 3000))

	collapsed := item.RawRender(100)
	expandable, ok := item.(Expandable)
	require.True(t, ok, "a view image must be expandable")

	require.True(t, expandable.ToggleExpanded())
	expanded := item.RawRender(100)
	require.Greater(t, lipgloss.Height(expanded), lipgloss.Height(collapsed),
		"the expanded drawing must be taller than the thumbnail")
	require.Contains(t, plainLines(expanded)[0], "space to collapse")
	require.Contains(t, plainLines(expanded)[0], "▼")

	require.False(t, expandable.ToggleExpanded())
	require.Equal(t, collapsed, item.RawRender(100),
		"collapsing again must restore the same layout")
}

// A repaint drops the cached render; the expanded state belongs to the item,
// so the next draw is still expanded.
func TestImageExpandedStateSurvivesRepaint(t *testing.T) {
	useTerminal(t)
	item := viewImageItem(t, tallImage(t, 800, 3000))

	item.(Expandable).ToggleExpanded()
	expanded := item.RawRender(100)

	ClearItemCache(item)
	repainted := item.RawRender(100)

	require.Equal(t, expanded, repainted)
	require.Contains(t, plainLines(repainted)[0], "space to collapse")
	require.Greater(t, lipgloss.Height(repainted), 8)
}

// "o" writes the image at full resolution to a temporary file, opens it, and
// the block reports the path in one line.
func TestImageOpenWritesTempFileAndReportsPath(t *testing.T) {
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

	handler, ok := item.(KeyEventHandler)
	require.True(t, ok, "a view image must handle keys")
	handled, cmd := handler.HandleKeyEvent(tea.KeyPressMsg{Code: 'o', Text: "o"})
	require.True(t, handled, "o must be handled by a view image")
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

// When no browser opens, the block says so plainly and still prints the path.
func TestImageOpenFailurePrintsPath(t *testing.T) {
	useTerminal(t)
	t.Setenv("TMPDIR", t.TempDir())

	openImage = func(string) error { return os.ErrNotExist }
	t.Cleanup(func() { openImage = defaultOpenImage })

	item := viewImageItem(t, tallImage(t, 32, 64))
	item.RawRender(100)

	_, cmd := item.(KeyEventHandler).HandleKeyEvent(tea.KeyPressMsg{Code: 'o', Text: "o"})
	require.NotNil(t, cmd)
	msg, ok := cmd().(ImageOpenResultMsg)
	require.True(t, ok)
	require.Contains(t, msg.Notice, "no browser to open; the image is at ")

	path := strings.TrimPrefix(msg.Notice, "no browser to open; the image is at ")
	require.FileExists(t, path)
}

// A terminal without colour cannot paint the picture: the block is the same
// one-line header with the same keys, never a broken frame.
func TestImageBlockNoProtocolShowsOnlyHeader(t *testing.T) {
	useTerminal(t)
	t.Setenv("TERM", "dumb")
	item := viewImageItem(t, tallImage(t, 800, 3000))

	out := item.RawRender(100)
	require.Equal(t, 1, lipgloss.Height(out),
		"without an image protocol only the header may be drawn:\n%s", out)

	header := plainLines(out)[0]
	require.Contains(t, header, "screenshot.png")
	require.Contains(t, header, "space to expand")
	require.Contains(t, header, "o to open")

	item.(Expandable).ToggleExpanded()
	require.Equal(t, 1, lipgloss.Height(item.RawRender(100)),
		"expanding without an image protocol must not draw a frame")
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
		require.Contains(t, header, "▶")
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
