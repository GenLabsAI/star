package cloud

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

func TestPromptBlocksCarriesImagesAndText(t *testing.T) {
	t.Parallel()
	image := message.Attachment{FileName: "shot.png", MimeType: "image/png", Content: []byte("png-bytes")}
	notes := message.Attachment{FileName: "notes.txt", MimeType: "text/plain", Content: []byte("hello notes")}
	archive := message.Attachment{FileName: "data.bin", MimeType: "application/octet-stream", Content: []byte{0x01, 0x02}}

	blocks := PromptBlocks("see attached", []message.Attachment{image, notes, archive})
	require.Len(t, blocks, 4)
	require.Equal(t, "text", blocks[0]["type"])
	require.Equal(t, "see attached", blocks[0]["text"])

	require.Equal(t, "image", blocks[1]["type"])
	require.Equal(t, "image/png", blocks[1]["mimeType"])
	decoded, err := base64.StdEncoding.DecodeString(blocks[1]["data"].(string))
	require.NoError(t, err)
	require.Equal(t, "png-bytes", string(decoded))

	require.Equal(t, "text", blocks[2]["type"])
	text := blocks[2]["text"].(string)
	require.Contains(t, text, "notes.txt")
	require.Contains(t, text, "hello notes")

	require.Equal(t, "resource", blocks[3]["type"])
	resource := blocks[3]["resource"].(map[string]any)
	require.Equal(t, "application/octet-stream", resource["mimeType"])
	decoded, err = base64.StdEncoding.DecodeString(resource["blob"].(string))
	require.NoError(t, err)
	require.Equal(t, []byte{0x01, 0x02}, decoded)
}

func TestPromptBlocksCarriesAudio(t *testing.T) {
	t.Parallel()
	audio := message.Attachment{FileName: "voice.mp3", MimeType: "audio/mpeg", Content: []byte("mp3")}
	blocks := PromptBlocks("listen", []message.Attachment{audio})
	require.Len(t, blocks, 2)
	require.Equal(t, "audio", blocks[1]["type"])
	require.Equal(t, "audio/mpeg", blocks[1]["mimeType"])
}

func TestPromptBlocksOversizeIsNamedNotSent(t *testing.T) {
	t.Parallel()
	big := message.Attachment{FileName: "huge.png", MimeType: "image/png", Content: make([]byte, maxInlineAttachment+1)}
	blocks := PromptBlocks("look", []message.Attachment{big})
	require.Len(t, blocks, 2)
	require.Equal(t, "text", blocks[1]["type"])
	require.Contains(t, blocks[1]["text"], "huge.png")
	require.Contains(t, blocks[1]["text"], "too large")
}

func TestPromptBlocksTextIsTruncated(t *testing.T) {
	t.Parallel()
	large := strings.Repeat("a", maxTextAttachment+10)
	note := message.Attachment{FileName: "big.txt", MimeType: "text/plain", Content: []byte(large)}
	blocks := PromptBlocks("read", []message.Attachment{note})
	require.Contains(t, blocks[1]["text"], "Truncated")
	require.Less(t, len(blocks[1]["text"].(string)), len(large)+200)
}
