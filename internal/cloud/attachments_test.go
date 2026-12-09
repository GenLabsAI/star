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
	prompt := blocks[0]["text"].(string)
	require.Contains(t, prompt, "see attached")
	require.Contains(t, prompt, AttachmentDir)
	require.Contains(t, prompt, "write a small one")

	require.Equal(t, "image", blocks[1]["type"])
	require.Equal(t, "image/png", blocks[1]["mimeType"])
	meta, ok := blocks[1]["_meta"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "shot.png", meta["fileName"])
	require.Equal(t, true, meta["attachment"])
	decoded, err := base64.StdEncoding.DecodeString(blocks[1]["data"].(string))
	require.NoError(t, err)
	require.Equal(t, "png-bytes", string(decoded))

	require.Equal(t, "resource", blocks[2]["type"])
	textResource := blocks[2]["resource"].(map[string]any)
	require.Equal(t, "text/plain", textResource["mimeType"])
	require.Equal(t, "hello notes", textResource["text"])
	require.Contains(t, textResource["uri"].(string), AttachmentDir+"/notes.txt")
	require.Equal(t, "notes.txt", blocks[2]["_meta"].(map[string]any)["fileName"])

	require.Equal(t, "resource", blocks[3]["type"])
	resource := blocks[3]["resource"].(map[string]any)
	require.Equal(t, "application/octet-stream", resource["mimeType"])
	require.NotContains(t, resource, "text")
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
	require.Equal(t, "voice.mp3", blocks[1]["_meta"].(map[string]any)["fileName"])
}

func TestPromptBlocksOversizeIsNamedNotSent(t *testing.T) {
	t.Parallel()
	big := message.Attachment{FileName: "huge.png", MimeType: "image/png", Content: make([]byte, maxInlineAttachment+1)}
	blocks := PromptBlocks("look", []message.Attachment{big})
	require.Len(t, blocks, 2)
	require.Equal(t, "text", blocks[1]["type"])
	require.Contains(t, blocks[1]["text"], "huge.png")
	require.Contains(t, blocks[1]["text"], "not uploaded")
	require.Contains(t, blocks[1]["text"], "MiB")
}

func TestPromptBlocksStopsAtTheTotalLimit(t *testing.T) {
	t.Parallel()
	each := maxInlineAttachment
	first := message.Attachment{FileName: "one.bin", MimeType: "application/octet-stream", Content: make([]byte, each)}
	second := message.Attachment{FileName: "two.bin", MimeType: "application/octet-stream", Content: make([]byte, each)}
	blocks := PromptBlocks("read", []message.Attachment{first, second})
	require.Len(t, blocks, 3)
	require.Equal(t, "resource", blocks[1]["type"])
	require.Equal(t, "text", blocks[2]["type"])
	require.Contains(t, blocks[2]["text"], "two.bin")
	require.Contains(t, blocks[2]["text"], "not uploaded")
}

func TestPromptBlocksLargeTextTravelsAsBytes(t *testing.T) {
	t.Parallel()
	large := strings.Repeat("a", maxTextAttachment+10)
	note := message.Attachment{FileName: "big.txt", MimeType: "text/plain", Content: []byte(large)}
	blocks := PromptBlocks("read", []message.Attachment{note})
	require.Len(t, blocks, 2)
	resource := blocks[1]["resource"].(map[string]any)
	require.NotContains(t, resource, "text")
	decoded, err := base64.StdEncoding.DecodeString(resource["blob"].(string))
	require.NoError(t, err)
	require.Equal(t, large, string(decoded))
}
