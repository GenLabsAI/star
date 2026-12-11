package harness

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/charmbracelet/crush/internal/agent/notify"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/pubsub"
)

// clientName and clientVersion identify star to the harness.
const (
	clientName    = "star"
	clientVersion = "1.0"
)

// cancelGrace bounds how long a cancelled turn waits for the harness to
// acknowledge the cancel before the process is stopped.
const cancelGrace = 5 * time.Second

// RunOptions configures one harness turn.
type RunOptions struct {
	// Dir is the project the harness works in: the user's own directory
	// for a local run.
	Dir string
	// DataDir is where star remembers the harness session for this star
	// session, so the next turn resumes the Claude Code conversation.
	DataDir string
	// Model and Provider only label the assistant message, so the
	// transcript shows what produced it.
	Model    string
	Provider string
	// PermissionMode is the harness session mode to request. Empty keeps
	// the adapter default.
	PermissionMode string
	// Permissions is star's permission service. The harness asks it for
	// each tool that needs approval, so the star dialog appears exactly
	// as it does for a native turn. Nil allows every request.
	Permissions permission.Service
	// Env is appended to the inherited environment, so the harness sees
	// the same shell the user runs. Empty means inherited only.
	Env []string
}

// RunSession runs one turn through the Claude Code harness and streams its
// events into star's message store. It returns when the turn ends.
func RunSession(ctx context.Context, msgs message.Service, runCompletions *pubsub.Broker[notify.RunComplete], sessionID, prompt string, attachments []message.Attachment, opts RunOptions) error {
	if msgs == nil {
		return fmt.Errorf("The Claude Code harness needs the local message store")
	}
	if err := Available(); err != nil {
		return err
	}

	// Store the user message first so the pending echo is replaced by the
	// stored message, exactly like a native turn.
	userParts := []message.ContentPart{message.TextContent{Text: prompt}}
	for _, a := range attachments {
		userParts = append(userParts, message.BinaryContent{Path: a.FilePath, MIMEType: a.MimeType, Data: a.Content})
	}
	if _, err := msgs.Create(ctx, sessionID, message.CreateMessageParams{Role: message.User, Parts: userParts}); err != nil {
		return fmt.Errorf("Failed to store prompt: %w", err)
	}

	turn := NewTurn(msgs, sessionID, opts.Model, opts.Provider)
	err := run(ctx, turn, sessionID, prompt, attachments, opts)

	finalizeCtx := context.Background()
	switch {
	case ctx.Err() != nil:
		turn.Finish(message.FinishReasonCanceled, "User canceled request")
	case err != nil:
		turn.Finish(message.FinishReasonError, err.Error())
	default:
		turn.Finish(message.FinishReasonEndTurn, "")
	}

	if runCompletions != nil {
		rc := notify.RunComplete{SessionID: sessionID, Cancelled: ctx.Err() != nil}
		if err != nil && ctx.Err() == nil {
			rc.Error = err.Error()
		}
		runCompletions.PublishMustDeliver(finalizeCtx, pubsub.UpdatedEvent, rc)
	}
	return err
}

// run owns the harness process for one turn: start, initialize, resume or
// create the session, send the prompt, then follow the updates until the
// prompt answers or the turn is cancelled.
func run(ctx context.Context, turn *Turn, sessionID, prompt string, attachments []message.Attachment, opts RunOptions) error {
	// Updates are recorded only once the conversation is in place: the
	// history a resumed session replays belongs to earlier turns, which
	// star already shows.
	var recording atomic.Bool
	client, err := Start(Command(), opts.Dir, append(os.Environ(), opts.Env...), func(params json.RawMessage) {
		if !recording.Load() {
			return
		}
		if uerr := turn.Apply(params); uerr != nil {
			slog.Error("Failed to apply harness update", "error", uerr)
		}
	}, func(method string, params json.RawMessage) (any, error) {
		return answer(ctx, method, params, sessionID, opts)
	})
	if err != nil {
		return err
	}
	defer client.Close()

	if err := client.Call(ctx, "initialize", map[string]any{
		"protocolVersion": 1,
		"clientCapabilities": map[string]any{
			"fs":       map[string]any{"readTextFile": true, "writeTextFile": true},
			"terminal": false,
		},
		"clientInfo": map[string]any{"name": clientName, "version": clientVersion},
	}, nil); err != nil {
		return harnessStartError(client, err)
	}

	var newSession struct {
		SessionID string `json:"sessionId"`
	}
	store := newStore(opts.DataDir)
	harnessSessionID := ""
	if previous := store.load(sessionID); previous != "" {
		// Resume the conversation Claude Code had with this star
		// session, so the new prompt adds to it instead of starting over.
		if err := client.Call(ctx, "session/load", map[string]any{
			"sessionId":  previous,
			"cwd":        opts.Dir,
			"mcpServers": []any{},
		}, &newSession); err != nil {
			slog.Warn("Could not resume the Claude Code session; starting a new one", "error", err)
		} else {
			harnessSessionID = previous
		}
	}
	if harnessSessionID == "" {
		if err := client.Call(ctx, "session/new", map[string]any{
			"cwd":        opts.Dir,
			"mcpServers": []any{},
		}, &newSession); err != nil {
			return harnessStartError(client, err)
		}
		if newSession.SessionID == "" {
			return fmt.Errorf("The Claude Code harness did not create a session")
		}
		harnessSessionID = newSession.SessionID
		if err := store.save(sessionID, harnessSessionID); err != nil {
			slog.Warn("Could not remember the Claude Code session", "error", err)
		}
	}
	// From here the updates are this turn's, so they belong in the
	// transcript.
	recording.Store(true)

	if opts.PermissionMode != "" {
		// A mode the adapter does not know is not fatal: the session keeps
		// its default and the turn runs.
		if err := client.Call(ctx, "session/set_mode", map[string]any{
			"sessionId": newSession.SessionID,
			"modeId":    opts.PermissionMode,
		}, nil); err != nil {
			slog.Debug("Harness did not accept the requested mode", "mode", opts.PermissionMode, "error", err)
		}
	}

	var result struct {
		StopReason string `json:"stopReason"`
	}
	promptErr := client.Call(ctx, "session/prompt", map[string]any{
		"sessionId": harnessSessionID,
		"prompt":    promptBlocks(prompt, attachments),
	}, &result)
	if promptErr == nil {
		return nil
	}
	if ctx.Err() != nil {
		// The user pressed esc: tell the harness to stop, then let the
		// process wind down instead of killing it mid-write.
		_ = client.Notify("session/cancel", map[string]any{"sessionId": harnessSessionID})
		select {
		case <-client.Done():
		case <-time.After(cancelGrace):
		}
		return ctx.Err()
	}
	return harnessStartError(client, promptErr)
}

// promptBlocks builds the ACP prompt: the text, plus any image the user
// attached, which the adapter forwards to Claude Code.
func promptBlocks(prompt string, attachments []message.Attachment) []any {
	blocks := []any{map[string]any{"type": "text", "text": prompt}}
	for _, a := range attachments {
		if a.MimeType == "" || !strings.HasPrefix(a.MimeType, "image/") {
			continue
		}
		blocks = append(blocks, map[string]any{
			"type":     "image",
			"mimeType": a.MimeType,
			"data":     base64.StdEncoding.EncodeToString(a.Content),
		})
	}
	return blocks
}

// harnessStartError adds the harness's own log to a failure, so a missing
// login or a broken install says what it needs instead of only "exited".
func harnessStartError(client *Client, err error) error {
	var rpcErr *rpcError
	if errors.As(err, &rpcErr) && rpcErr.Message != "" {
		if strings.Contains(strings.ToLower(rpcErr.Message), "authentication") {
			return fmt.Errorf("The Claude Code harness is not signed in. Run `claude` once on this machine to sign in, or set ANTHROPIC_API_KEY, then try again")
		}
		return fmt.Errorf("The Claude Code harness refused the turn: %s", rpcErr.Message)
	}
	if log := client.Log(); log != "" {
		if len(log) > 800 {
			log = log[len(log)-800:]
		}
		return fmt.Errorf("%w\n%s", err, log)
	}
	return err
}

// answer serves the harness's requests to star: file access and the
// permission prompts for tools that change the user's machine.
func answer(ctx context.Context, method string, params json.RawMessage, sessionID string, opts RunOptions) (any, error) {
	switch method {
	case "fs/read_text_file":
		var p struct {
			Path  string `json:"path"`
			Line  *int   `json:"line"`
			Limit *int   `json:"limit"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		data, err := os.ReadFile(p.Path)
		if err != nil {
			return nil, err
		}
		content := string(data)
		if p.Line != nil || p.Limit != nil {
			content = sliceLines(content, p.Line, p.Limit)
		}
		return map[string]any{"content": content}, nil

	case "fs/write_text_file":
		var p struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(p.Path), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(p.Path, []byte(p.Content), 0o644); err != nil {
			return nil, err
		}
		return map[string]any{}, nil

	case "session/request_permission":
		return requestPermission(ctx, params, sessionID, opts)
	}
	return nil, fmt.Errorf("method not supported: %s", method)
}

// requestPermission asks star's permission service about one harness tool
// call and answers the harness with the option the user chose. The request
// carries the same fields a native star tool call sends, so the dialog
// shows the command or the diff instead of only a tool name.
func requestPermission(ctx context.Context, params json.RawMessage, sessionID string, opts RunOptions) (any, error) {
	var p struct {
		ToolCall struct {
			ToolCallID string `json:"toolCallId"`
			Name       string `json:"name"`
			Title      string `json:"title"`
			Kind       string `json:"kind"`
			RawInput   any    `json:"rawInput"`
		} `json:"toolCall"`
		Options []struct {
			OptionID string `json:"optionId"`
			Name     string `json:"name"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, err
	}

	allowID, denyID := permissionOptions(p.Options)
	granted := true
	if opts.Permissions != nil {
		ok, err := opts.Permissions.Request(ctx, permissionRequestFor(sessionID, opts.Dir, p.ToolCall.ToolCallID, p.ToolCall.Name, p.ToolCall.Kind, p.ToolCall.Title, p.ToolCall.RawInput))
		if err != nil && ctx.Err() == nil {
			slog.Warn("Permission request failed; denying the harness call", "error", err)
		}
		granted = ok
	}

	optionID := denyID
	if granted {
		optionID = allowID
	}
	if optionID == "" {
		return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
	}
	return map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": optionID}}, nil
}

// permissionOptions picks the one-off allow and deny option ids, keeping
// the harness's ranking (allow_once before allow_always).
func permissionOptions(options []struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}) (allow, deny string) {
	for _, o := range options {
		kind := strings.ToLower(o.Kind)
		switch {
		case allow == "" && strings.HasPrefix(kind, "allow"):
			allow = o.OptionID
		case deny == "" && strings.HasPrefix(kind, "reject"):
			deny = o.OptionID
		}
	}
	return allow, deny
}

// permissionRequestFor builds the star permission request for one harness
// tool call. Field names follow the native tools (bash, edit, write, view)
// so the permission dialog and its "allow for session" grant read the same
// as they do for a native turn.
func permissionRequestFor(sessionID, workDir, callID, harnessName, kind, title string, input any) permission.CreatePermissionRequest {
	name := mapClaudeTool(harnessName)
	if name == "" {
		name = toolName(kind, title, nil)
	}
	fields, _ := input.(map[string]any)
	req := permission.CreatePermissionRequest{
		SessionID:   sessionID,
		ToolCallID:  callID,
		ToolName:    name,
		Description: title,
		Path:        workDir,
	}
	switch name {
	case "bash":
		req.Action = "execute"
		req.Params = map[string]any{
			"description": title,
			"command":     stringField(fields, "command"),
			"working_dir": workDir,
		}
	case "edit", "write", "multiedit":
		req.Action = "write"
		path := firstStringField(fields, "file_path", "path", "notebook_path")
		if path == "" {
			path = workDir
		} else {
			req.Path = filepath.Dir(path)
		}
		params := map[string]any{"file_path": path}
		if old := firstStringField(fields, "old_string", "old_content"); old != "" {
			params["old_content"] = old
		}
		if next := firstStringField(fields, "new_string", "new_content", "content"); next != "" {
			params["new_content"] = next
		}
		req.Params = params
	case "view":
		req.Action = "read"
		path := firstStringField(fields, "file_path", "path", "notebook_path")
		if path != "" {
			req.Path = filepath.Dir(path)
		}
		req.Params = map[string]any{"file_path": path}
	default:
		req.Action = "execute"
		req.Params = input
	}
	return req
}

// stringField reads one string field from a decoded JSON object.
func stringField(fields map[string]any, key string) string {
	value, _ := fields[key].(string)
	return value
}

// firstStringField returns the first present string field.
func firstStringField(fields map[string]any, keys ...string) string {
	for _, key := range keys {
		if value := stringField(fields, key); value != "" {
			return value
		}
	}
	return ""
}

// sliceLines applies ACP's optional line and limit window.
func sliceLines(content string, line, limit *int) string {
	lines := strings.Split(content, "\n")
	start := 0
	if line != nil && *line > 1 {
		start = *line - 1
	}
	if start >= len(lines) {
		return ""
	}
	end := len(lines)
	if limit != nil && *limit > 0 && start+*limit < end {
		end = start + *limit
	}
	return strings.Join(lines[start:end], "\n")
}
