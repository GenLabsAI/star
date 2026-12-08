package chat

import (
	"encoding/json"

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

	if earlyState, ok := toolEarlyStateContent(sty, opts, cappedWidth); ok {
		return joinToolParts(header, earlyState)
	}

	// A screenshot is drawn in the transcript, not described: the same image
	// block a view of a picture uses, collapsed to a thumbnail until space is
	// pressed. It stays visible while the call is collapsed.
	if image := b.imageFor(opts.ToolCall, opts.Result); image != nil {
		return image.render(sty, cappedWidth, opts.ExpandedContent)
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

// HandleKeyEvent implements KeyEventHandler. "o" opens the screenshot in the
// browser at full resolution; every other key keeps the normal tool
// behaviour, so "c"/"y" still copy the call.
func (b *BrowserToolMessageItem) HandleKeyEvent(key tea.KeyMsg) (bool, tea.Cmd) {
	if key.String() == "o" {
		if image := b.imageBlock(); image != nil {
			id := b.ToolCall().ID
			return true, func() tea.Msg {
				return ImageOpenResultMsg{ItemID: id, Notice: image.open()}
			}
		}
	}
	return b.baseToolMessageItem.HandleKeyEvent(key)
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
