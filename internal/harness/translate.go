package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/charmbracelet/crush/internal/message"
	"github.com/coder/acp-go-sdk"
)

// Turn turns the harness's ACP session updates into the message-store
// writes the local coordinator makes: text chunks append to the open
// assistant message, tool frames add or finish tool-call parts, and a
// completed tool call records a tool message and closes the step. The TUI
// renders those writes through its normal pipeline, so a Claude Code turn
// looks exactly like a star turn.
type Turn struct {
	msgs      message.Service
	sessionID string
	model     string
	provider  string
	assistant *message.Message
}

// NewTurn builds the translator for one turn.
func NewTurn(msgs message.Service, sessionID, model, provider string) *Turn {
	return &Turn{msgs: msgs, sessionID: sessionID, model: model, provider: provider}
}

// current returns the open assistant message, creating one if needed.
func (t *Turn) current() (*message.Message, error) {
	if t.assistant != nil {
		return t.assistant, nil
	}
	msg, err := t.msgs.Create(context.Background(), t.sessionID, message.CreateMessageParams{
		Role:     message.Assistant,
		Parts:    []message.ContentPart{},
		Model:    t.model,
		Provider: t.provider,
	})
	if err != nil {
		return nil, fmt.Errorf("Failed to create assistant message: %w", err)
	}
	t.assistant = &msg
	return t.assistant, nil
}

// Finish closes the open assistant message with a terminal reason.
func (t *Turn) Finish(reason message.FinishReason, detail string) {
	if t.assistant == nil {
		return
	}
	msg := t.assistant
	msg.AddFinish(reason, detail, "")
	ctx := context.Background()
	if err := t.msgs.Update(ctx, *msg); err != nil {
		slog.Error("Failed to finalize harness assistant message", "error", err)
	}
	if err := t.msgs.Flush(ctx, msg.ID); err != nil {
		slog.Error("Failed to flush harness assistant message", "error", err)
	}
	t.assistant = nil
}

// Apply decodes one session/update notification and mirrors the local
// coordinator's callbacks.
func (t *Turn) Apply(params json.RawMessage) error {
	var notification acp.SessionNotification
	if err := json.Unmarshal(params, &notification); err != nil {
		// Update kinds star does not model yet (plans, command lists,
		// mode changes) must not break a turn.
		slog.Debug("Ignored unmodeled harness update", "error", err)
		return nil
	}
	update := notification.Update
	ctx := context.Background()

	switch {
	case update.AgentMessageChunk != nil:
		text := contentBlockText(update.AgentMessageChunk.Content)
		if text == "" {
			return nil
		}
		assistant, err := t.current()
		if err != nil {
			return err
		}
		assistant.AppendContent(text)
		return t.msgs.Update(ctx, *assistant)

	case update.AgentThoughtChunk != nil:
		text := contentBlockText(update.AgentThoughtChunk.Content)
		if text == "" {
			return nil
		}
		assistant, err := t.current()
		if err != nil {
			return err
		}
		assistant.AppendReasoningContent(text)
		return t.msgs.Update(ctx, *assistant)

	case update.ToolCall != nil:
		tc := update.ToolCall
		assistant, err := t.current()
		if err != nil {
			return err
		}
		// Keep the call unfinished until its terminal frame: a finished
		// call folds into a summary group immediately, and a grouped item
		// can no longer receive its result.
		call := message.ToolCall{
			ID:   string(tc.ToolCallId),
			Name: toolName(string(tc.Kind), tc.Title, tc.Meta),
		}
		if raw, ok := marshalRaw(tc.RawInput); ok {
			call.Input = raw
		}
		assistant.AddToolCall(call)
		return t.msgs.Update(ctx, *assistant)

	case update.ToolCallUpdate != nil:
		return t.applyToolCallUpdate(update.ToolCallUpdate)
	}
	return nil
}

// applyToolCallUpdate folds a terminal tool frame into the transcript: the
// in-flight call is marked finished, the tool message records its output,
// and the assistant message is closed so the next step opens a new one.
func (t *Turn) applyToolCallUpdate(tu *acp.SessionToolCallUpdate) error {
	ctx := context.Background()
	callID := string(tu.ToolCallId)

	var call message.ToolCall
	found := false
	if t.assistant != nil {
		for _, part := range t.assistant.Parts {
			if tc, ok := part.(message.ToolCall); ok && tc.ID == callID {
				call = tc
				found = true
				break
			}
		}
	}
	if !found {
		call = message.ToolCall{ID: callID, Name: toolName(kindOf(tu.Kind), strOrEmpty(tu.Title), tu.Meta)}
	}
	if tu.RawInput != nil {
		if raw, ok := marshalRaw(tu.RawInput); ok {
			call.Input = raw
		}
	}

	if tu.Status == nil || (*tu.Status != acp.ToolCallStatusCompleted && *tu.Status != acp.ToolCallStatusFailed) {
		assistant, err := t.current()
		if err != nil {
			return err
		}
		assistant.AddToolCall(call)
		return t.msgs.Update(ctx, *assistant)
	}

	call.Finished = true
	text, _ := toolCallContentText(tu.Content)
	if text == "" {
		text = toolResponseText(tu.Meta)
	}
	if text == "" {
		text = string(*tu.Status)
	}
	isErr := *tu.Status == acp.ToolCallStatusFailed
	if call.Name == "" {
		call.Name = toolName("", strOrEmpty(tu.Title), tu.Meta)
	}

	if _, err := t.msgs.Create(ctx, t.sessionID, message.CreateMessageParams{
		Role:  message.Tool,
		Parts: []message.ContentPart{message.ToolResult{ToolCallID: callID, Name: call.Name, Content: text, IsError: isErr}},
	}); err != nil {
		return err
	}

	assistant, err := t.current()
	if err != nil {
		return err
	}
	assistant.AddToolCall(call)
	if err := t.msgs.Update(ctx, *assistant); err != nil {
		return err
	}
	t.Finish(message.FinishReasonToolUse, "")
	return nil
}

// toolName maps a harness tool frame to the star tool name the chat
// renderers know. The adapter repeats Claude Code's own tool name in
// _meta.claudeCode.toolName; ACP's kind is the portable fallback.
func toolName(kind, title string, meta any) string {
	if m, ok := meta.(map[string]any); ok {
		if cc, ok := m["claudeCode"].(map[string]any); ok {
			if name, ok := cc["toolName"].(string); ok && name != "" {
				return mapClaudeTool(name)
			}
		}
		if name, ok := m["starToolName"].(string); ok && name != "" {
			return name
		}
	}
	if name := mapClaudeTool(title); name != "" {
		return name
	}
	switch strings.ToLower(kind) {
	case "execute":
		return "bash"
	case "read":
		return "view"
	case "edit", "move":
		return "edit"
	case "delete":
		return "bash"
	case "search":
		return "grep"
	case "fetch":
		return "web_fetch"
	case "think":
		return "think"
	}
	return "bash"
}

// mapClaudeTool translates Claude Code tool names (and the ACP titles that
// repeat them) to the star names used by the chat renderers.
func mapClaudeTool(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "bash", "bashoutput", "killshell":
		return "bash"
	case "read", "notebookread":
		return "view"
	case "write":
		return "write"
	case "edit", "notebookedit":
		return "edit"
	case "multiedit":
		return "multiedit"
	case "grep":
		return "grep"
	case "glob":
		return "glob"
	case "ls", "list":
		return "ls"
	case "webfetch":
		return "web_fetch"
	case "websearch":
		return "web_search"
	case "task", "agent":
		return "agent"
	case "todowrite", "todoread":
		return "todos"
	case "exitplanmode", "enterplanmode":
		return "bash"
	}
	return ""
}

func kindOf(k *acp.ToolKind) string {
	if k == nil {
		return ""
	}
	return string(*k)
}

func strOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func marshalRaw(v any) (string, bool) {
	if v == nil {
		return "", false
	}
	data, err := json.Marshal(v)
	if err != nil {
		return "", false
	}
	return string(data), true
}

// contentBlockText extracts plain text from an ACP content block.
func contentBlockText(block acp.ContentBlock) string {
	if block.Text != nil {
		return block.Text.Text
	}
	return ""
}

// toolResponseText reads the harness's own tool output. The adapter puts
// Claude Code's structured result in _meta.claudeCode.toolResponse instead
// of ACP content blocks, so a bash call's stdout would otherwise be lost
// and every tool row would read "completed".
func toolResponseText(meta any) string {
	m, ok := meta.(map[string]any)
	if !ok {
		return ""
	}
	cc, ok := m["claudeCode"].(map[string]any)
	if !ok {
		return ""
	}
	resp, ok := cc["toolResponse"]
	if !ok || resp == nil {
		return ""
	}
	if fields, ok := resp.(map[string]any); ok {
		stdout, _ := fields["stdout"].(string)
		stderr, _ := fields["stderr"].(string)
		switch {
		case stdout != "" && stderr != "":
			return stdout + "\n" + stderr
		case stdout != "":
			return stdout
		case stderr != "":
			return stderr
		}
	}
	data, err := json.Marshal(resp)
	if err != nil {
		return ""
	}
	return string(data)
}

// toolCallContentText extracts the text of tool result content blocks.
func toolCallContentText(content []acp.ToolCallContent) (string, bool) {
	var sb strings.Builder
	found := false
	for _, c := range content {
		if c.Content != nil {
			if t := contentBlockText(c.Content.Content); t != "" {
				sb.WriteString(t)
				found = true
			}
		}
	}
	return sb.String(), found
}
