package cloud

// Prompt content blocks: everything the user attached travels with the
// prompt, so a cloud turn can see a screenshot or a file exactly like a
// local turn can. Images and audio stay native blocks; every other file
// rides as an embedded ACP resource. The orb's harness writes each block
// into attachments/ before the agent reads the prompt, so a PDF, a zip
// or a database file becomes a real file on the orb instead of base64 in
// the model's context.

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"path/filepath"

	"github.com/charmbracelet/crush/internal/message"
)

const (
	// AttachmentDir is the folder the cloud harness fills on the orb with
	// this message's attachments, relative to its working directory.
	AttachmentDir = "attachments"

	// maxInlineAttachment caps one attachment sent inline. The prompt is a
	// single websocket frame from Star to the orb, so the base64 form is
	// what has to fit: 2 MiB of bytes is about 2.7 MiB once encoded.
	maxInlineAttachment = 2 << 20
	// maxInlineTotal caps all attachment bytes in one prompt, keeping the
	// whole frame under the 4 MiB the relay and the ACP bridge read.
	maxInlineTotal = 5 << 19
	// maxTextAttachment is the largest text file carried as readable
	// resource text; larger text travels as bytes so nothing is truncated.
	maxTextAttachment = 256 << 10
)

// attachmentNote tells the agent where attachments land and what to do
// with a format it has no reader for.
const attachmentNote = "Attachments travel with this message as ACP content blocks. " +
	"The cloud harness writes each one under " + AttachmentDir + "/ on the cloud machine and lists " +
	"its absolute path in the notes that follow, so open them with your normal tools. " +
	"If this environment has no reader for a format, write a small one on the spot and use it."

// PromptBlocks builds the ACP prompt: the instruction text first, then each
// attachment as the richest canonical block the protocol supports. A file
// the wire cannot carry is named in a text block with its size, so the agent
// still knows it exists and can ask for another route.
func PromptBlocks(prompt string, attachments []message.Attachment) []map[string]any {
	if len(attachments) > 0 {
		prompt += "\n\n" + attachmentNote
	}
	blocks := []map[string]any{textBlock(prompt)}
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
		if size > maxInlineAttachment {
			blocks = append(blocks, textBlock("\n(Attachment \""+attachmentName(a)+"\" was not uploaded: it is "+
				mebibytes(size)+", over the "+mebibytes(maxInlineAttachment)+" one cloud message can carry.)"))
			continue
		}
		if total+size > maxInlineTotal {
			blocks = append(blocks, textBlock("\n(Attachment \""+attachmentName(a)+"\" was not uploaded: this message "+
				"already carries the "+mebibytes(maxInlineTotal)+" of attachments a cloud prompt can hold.)"))
			continue
		}
		total += size
		switch {
		case a.IsImage():
			blocks = append(blocks, mediaBlock("image", a))
		case a.IsAudio():
			blocks = append(blocks, mediaBlock("audio", a))
		default:
			blocks = append(blocks, resourceBlock(a))
		}
	}
	return blocks
}

// mediaBlock sends an image or audio attachment as its native ACP block,
// with the file name in _meta so the harness can also write it to disk.
func mediaBlock(kind string, a message.Attachment) map[string]any {
	return map[string]any{
		"type":     kind,
		"mimeType": a.MimeType,
		"data":     base64.StdEncoding.EncodeToString(a.Content),
		"_meta":    attachmentMeta(a),
	}
}

// resourceBlock sends any other attachment as an embedded resource. Text
// small enough to read stays inline in the block itself, so a harness that
// forwards resources untouched still hands the agent something usable.
func resourceBlock(a message.Attachment) map[string]any {
	resource := map[string]any{
		"uri":      attachmentURI(a),
		"mimeType": a.MimeType,
	}
	if a.IsText() && len(a.Content) <= maxTextAttachment {
		resource["text"] = string(a.Content)
	} else {
		resource["blob"] = base64.StdEncoding.EncodeToString(a.Content)
	}
	return map[string]any{
		"type":     "resource",
		"resource": resource,
		"_meta":    attachmentMeta(a),
	}
}

func attachmentMeta(a message.Attachment) map[string]any {
	return map[string]any{
		"fileName":   attachmentName(a),
		"attachment": true,
	}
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
	return "file:///" + AttachmentDir + "/" + url.PathEscape(attachmentName(a))
}

// mebibytes formats a size for a prompt note, where exact bytes do not
// help the agent and a human-readable number does.
func mebibytes(n int) string {
	return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
}
