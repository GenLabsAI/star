package cloud

// Prompt content blocks: everything the user attached travels with the
// prompt, so a cloud turn can see a screenshot or a file exactly like a
// local turn can.

import (
	"encoding/base64"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/crush/internal/message"
)

const (
	// maxInlineAttachment caps one attachment sent inline. Larger
	// files are named in the prompt instead of blowing up the frame.
	maxInlineAttachment = 8 << 20
	// maxInlineTotal caps all attachment bytes in one prompt.
	maxInlineTotal = 16 << 20
	// maxTextAttachment caps a text file inlined into the prompt.
	maxTextAttachment = 256 << 10
)

// PromptBlocks builds the ACP prompt: the instruction text first, then
// each attachment in the richest block the protocol supports. Images and
// audio are native blocks; text files are inlined; any other file is an
// embedded resource with its bytes base64-encoded. Attachments the
// protocol cannot carry are described in a text block so the agent still
// knows they exist.
func PromptBlocks(prompt string, attachments []message.Attachment) []map[string]any {
	blocks := []map[string]any{{
		"type": "text",
		"text": prompt,
	}}
	total := 0
	for _, a := range attachments {
		if len(blocks) > 32 {
			blocks = append(blocks, textBlock("\n(More attachments were omitted: too many for one prompt.)"))
			break
		}
		size := len(a.Content)
		if size == 0 {
			continue
		}
		if size > maxInlineAttachment || total+size > maxInlineTotal {
			blocks = append(blocks, textBlock("\n(Attachment \""+attachmentName(a)+"\" was omitted: it is too large to inline.)"))
			continue
		}
		total += size
		switch {
		case a.IsImage():
			blocks = append(blocks, map[string]any{
				"type":     "image",
				"mimeType": a.MimeType,
				"data":     base64.StdEncoding.EncodeToString(a.Content),
			})
		case a.IsAudio():
			blocks = append(blocks, map[string]any{
				"type":     "audio",
				"mimeType": a.MimeType,
				"data":     base64.StdEncoding.EncodeToString(a.Content),
			})
		case a.IsText():
			text := string(a.Content)
			if len(text) > maxTextAttachment {
				text = text[:maxTextAttachment] + "\n\n(Truncated: file is larger than the inline limit.)"
			}
			blocks = append(blocks, textBlock(
				"\n\nAttached file \""+attachmentName(a)+"\":\n\n```\n"+text+"\n```",
			))
		default:
			blocks = append(blocks, map[string]any{
				"type": "resource",
				"resource": map[string]any{
					"uri":      attachmentURI(a),
					"mimeType": a.MimeType,
					"blob":     base64.StdEncoding.EncodeToString(a.Content),
				},
			})
		}
	}
	return blocks
}

func textBlock(text string) map[string]any {
	return map[string]any{"type": "text", "text": text}
}

func attachmentName(a message.Attachment) string {
	if a.FileName != "" {
		return a.FileName
	}
	if a.FilePath != "" {
		return filepath.Base(a.FilePath)
	}
	return "attachment"
}

func attachmentURI(a message.Attachment) string {
	name := attachmentName(a)
	name = strings.ReplaceAll(name, " ", "%20")
	return "file:///" + strings.TrimPrefix(name, "/")
}
