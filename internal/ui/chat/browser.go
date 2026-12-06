package chat

import (
	"encoding/json"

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
	return newBaseToolMessageItem(sty, toolCall, result, &BrowserToolRenderContext{}, canceled)
}

// BrowserToolRenderContext renders browser tool messages.
type BrowserToolRenderContext struct{}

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

	if opts.HasEmptyResult() || !opts.ExpandedContent {
		return header
	}

	body := toolOutputMarkdownContent(sty, opts.Result.Content, cappedWidth, true)
	return joinToolParts(header, body)
}
