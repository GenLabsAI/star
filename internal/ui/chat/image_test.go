package chat

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func newImageViewItem(t *testing.T, show bool) ToolMessageItem {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 200, 200))))

	sty := styles.CharmtonePantera()
	item := NewToolMessageItem(&sty, "m1",
		message.ToolCall{ID: "c1", Name: "view", Input: `{"file_path":"/tmp/cat.png"}`, Finished: true},
		&message.ToolResult{
			ToolCallID: "c1",
			Data:       base64.StdEncoding.EncodeToString(buf.Bytes()),
			MIMEType:   "image/png",
		}, false, "/tmp",
	)
	item.(ImageShower).SetShowImages(show)
	return item
}

// A view of an image draws the image block's header and thumbnail. The base
// tool item's terminal image overlay stays off so the picture does not paint
// twice.
func TestToolImageShown(t *testing.T) {
	t.Parallel()

	item := newImageViewItem(t, true)
	out := ansi.Strip(item.Render(120))

	require.Contains(t, out, "image cat.png")
	require.Contains(t, out, "200x200")
	require.Contains(t, out, "double-click to open")
	require.NotContains(t, out, "Loaded Image")
	require.Empty(t, item.(ImageShower).Images(120))
	require.Nil(t, item.(ImageShower).DecodeImage())
	require.True(t, item.(*ViewToolMessageItem).OwnRow())
}

// The show-images toggle belongs to the base overlay, which is off for an
// image block: the block keeps its single look either way.
func TestToolImageHidden(t *testing.T) {
	t.Parallel()

	shown := ansi.Strip(newImageViewItem(t, true).Render(120))
	hidden := ansi.Strip(newImageViewItem(t, false).Render(120))

	require.Equal(t, strings.Count(shown, "\n"), strings.Count(hidden, "\n"))
	require.Contains(t, hidden, "image cat.png")
	require.Empty(t, newImageViewItem(t, false).(ImageShower).Images(120))
}
