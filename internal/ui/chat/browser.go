package chat

import (
	"encoding/json"
	"image"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/styles"
)

// -----------------------------------------------------------------------------
// Browser Tool
// -----------------------------------------------------------------------------

// BrowserToolMessageItem is a message item that represents a browser tool call.
type BrowserToolMessageItem struct {
	*baseToolMessageItem
}

var _ ToolMessageItem = (*BrowserToolMessageItem)(nil)

// NewBrowserToolMessageItem creates a new [BrowserToolMessageItem].
func NewBrowserToolMessageItem(
	sty *styles.Styles,
	toolCall message.ToolCall,
	result *message.ToolResult,
	canceled bool,
) ToolMessageItem {
	return &BrowserToolMessageItem{
		baseToolMessageItem: newBaseToolMessageItem(sty, toolCall, result, &BrowserToolRenderContext{}, canceled),
	}
}

// The screenshot block draws its own picture, so the base tool item's
// terminal image overlay stays off for it; otherwise the picture paints twice.
func (*BrowserToolMessageItem) SetShowImages(bool)           {}
func (*BrowserToolMessageItem) DecodeImage() tea.Cmd         { return nil }
func (*BrowserToolMessageItem) SetImage(string, image.Image) {}
func (*BrowserToolMessageItem) Images(int) []tea.Image       { return nil }

// BrowserToolRenderContext renders browser tool messages. It holds the block
// state for a screenshot, so a repaint keeps the picture and its notice.
type BrowserToolRenderContext struct {
	image *imageBlock
}

// RenderTool implements the [ToolRenderer] interface.
func (b *BrowserToolRenderContext) RenderTool(sty *styles.Styles, width int, opts *ToolRenderOpts) string {
	cappedWidth := cappedMessageWidth(width)
	if opts.IsStreamingInput() {
		return pendingTool(sty, "Browser", opts.Anim, opts.Compact)
	}

	var params tools.BrowserParams
	if err := json.Unmarshal([]byte(opts.ToolCall.Input), &params); err != nil {
		return toolErrorContent(sty, &message.ToolResult{Content: "Invalid parameters"}, cappedWidth)
	}

	// The header names the step and its target, which is what a reader
	// scanning a login flow needs: navigate <url>, fill @e2, click @e4.
	toolParams := []string{params.Action}
	for _, target := range []string{params.URL, params.Ref, params.Key, params.Value, params.Text} {
		if target != "" {
			toolParams = append(toolParams, target)
			break
		}
	}
	header := toolHeader(sty, opts.Status, "Browser", cappedWidth, opts, toolParams...)
	if opts.Compact {
		return header
	}

	if block, ok := toolStateBlock(sty, opts, cappedWidth, header); ok {
		return block
	}

	// A screenshot is drawn in the transcript, not described: the same image
	// block a view of a picture uses, and only as a thumbnail. A double click
	// opens the original in the browser.
	if image := b.imageFor(opts.ToolCall, opts.Result); image != nil {
		return image.render(sty, cappedWidth)
	}

	if opts.HasEmptyResult() || !opts.ExpandedContent {
		return header
	}

	body := toolOutputMarkdownContent(sty, opts.Result.Content, cappedWidth, true)
	return joinToolParts(header, body)
}

// imageBlock returns the block for this call, creating or reusing it as
// needed so keys and renders share one state.
func (b *BrowserToolMessageItem) imageBlock() *imageBlock {
	rc, ok := b.toolRenderer.(*BrowserToolRenderContext)
	if !ok {
		return nil
	}
	return rc.imageFor(b.ToolCall(), b.Result())
}

// HandleDoubleClick implements MouseDoubleClickHandler. A double click on a
// screenshot block opens the original picture in the browser. A browser call
// without a screenshot keeps the chat's normal word selection.
func (b *BrowserToolMessageItem) HandleDoubleClick(x, y int) (bool, tea.Cmd) {
	image := b.imageBlock()
	if image == nil {
		return false, nil
	}
	id := b.ToolCall().ID
	return true, func() tea.Msg {
		return ImageOpenResultMsg{ItemID: id, Notice: image.open()}
	}
}

// ToggleExpanded implements Expandable. A screenshot block is always a
// thumbnail, so there is no full-size terminal view to open.
func (b *BrowserToolMessageItem) ToggleExpanded() bool {
	if b.imageBlock() != nil {
		return false
	}
	return b.baseToolMessageItem.ToggleExpanded()
}

// SetExpanded implements the group's expandable contract. It is a no-op for a
// screenshot block, which has no second, full-size state.
func (b *BrowserToolMessageItem) SetExpanded(expanded bool) {
	if b.imageBlock() != nil {
		return
	}
	b.baseToolMessageItem.SetExpanded(expanded)
}

// SetImageNotice stores the result of opening a screenshot and invalidates the
// cached render, so the new line shows on the next draw.
func (b *BrowserToolMessageItem) SetImageNotice(notice string) {
	rc, ok := b.toolRenderer.(*BrowserToolRenderContext)
	if !ok || rc.image == nil {
		return
	}
	rc.image.notice = notice
	b.clearCache()
	b.Bump()
}

// OwnRow reports whether the call must not be folded into a tool group. A
// screenshot keeps its own row, or its picture and keys would hide behind a
// count.
func (b *BrowserToolMessageItem) OwnRow() bool {
	return b.imageBlock() != nil
}

// imageFor returns the block for a screenshot result, reusing the state
// already held for this call. A repaint must not drop the decoded image or
// the last browser notice.
func (b *BrowserToolRenderContext) imageFor(tc message.ToolCall, result *message.ToolResult) *imageBlock {
	fresh := newImageBlock(tc, result)
	if fresh == nil {
		return nil
	}
	if b.image != nil && b.image.id == fresh.id && len(b.image.data) == len(fresh.data) {
		return b.image
	}
	b.image = fresh
	return fresh
}
