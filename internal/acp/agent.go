package acp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"charm.land/catwalk/v3/pkg/catwalk"
	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/agent/hyper"
	"github.com/charmbracelet/crush/internal/app"
	"github.com/charmbracelet/crush/internal/attention"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/csync"
	"github.com/charmbracelet/crush/internal/filepathext"
	"github.com/charmbracelet/crush/internal/fork"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/version"
	"github.com/coder/acp-go-sdk"
)

// Agent implements the acp.Agent interface to handle ACP protocol methods.
type Agent struct {
	app          *app.App
	conn         *acp.AgentSideConnection
	sinks        *csync.Map[string, *Sink]
	sessionModes *csync.Map[string, acp.SessionModeId]

	// presence records which sessions Star Desktop shows, so the terminal
	// leaves their notices to Paseo. It is set up by enablePresence and
	// refreshed on a ticker while this process runs.
	presenceMu   sync.Mutex
	presenceDir  string
	presenceStop chan struct{}
	presenceOnce sync.Once
}

// Compile-time interface checks.
var (
	_ acp.Agent       = (*Agent)(nil)
	_ acp.AgentLoader = (*Agent)(nil)
)

const (
	// authMethodLocal is the method Star advertised before it dropped the
	// auth step. Nothing is advertised now, but clients that call
	// `authenticate` anyway are still answered instead of failing.
	authMethodLocal acp.AuthMethodId  = "local"
	modeAsk         acp.SessionModeId = "ask"
	modeCode        acp.SessionModeId = "code"
)

var availableSessionModes = []acp.SessionMode{
	{
		Id:          modeAsk,
		Name:        "Ask",
		Description: acp.Ptr("Request permission before making changes"),
	},
	{
		Id:          modeCode,
		Name:        "Code",
		Description: acp.Ptr("Write and modify code with full tool access"),
	},
}

// NewAgent creates a new ACP agent backed by a Star app instance.
func NewAgent(app *app.App) *Agent {
	return &Agent{
		app:          app,
		sinks:        csync.NewMap[string, *Sink](),
		sessionModes: csync.NewMap[string, acp.SessionModeId](),
	}
}

// SetAgentConnection stores the connection for sending notifications.
func (a *Agent) SetAgentConnection(conn *acp.AgentSideConnection) {
	a.conn = conn
}

// Initialize handles the ACP initialize request.
//
// Star advertises no auth methods: it is a local stdio process the client
// itself spawned, with no account and no credential behind the handshake.
// Crush's "Local" method only toggled a flag of its own, and every client
// that respected it had to stop and ask the user for a step that decided
// nothing. Star Cloud login runs apart from ACP, in the CLI.
func (a *Agent) Initialize(ctx context.Context, params acp.InitializeRequest) (acp.InitializeResponse, error) {
	slog.Debug("ACP Initialize", "protocol_version", params.ProtocolVersion)

	return acp.InitializeResponse{
		ProtocolVersion: acp.ProtocolVersionNumber,
		AgentCapabilities: acp.AgentCapabilities{
			LoadSession: true,
			McpCapabilities: acp.McpCapabilities{
				Http: false,
				Sse:  false,
			},
			PromptCapabilities: acp.PromptCapabilities{
				EmbeddedContext: true,
				Audio:           false,
				Image:           false,
			},
		},
		AgentInfo: &acp.Implementation{
			Name:    "star",
			Title:   acp.Ptr("Star"),
			Version: version.Version,
		},
	}, nil
}

// Authenticate handles authentication requests.
//
// Nothing needs authenticating, so this only answers clients that call it on
// their own: `local` is the one method Star ever advertised.
func (a *Agent) Authenticate(ctx context.Context, params acp.AuthenticateRequest) (acp.AuthenticateResponse, error) {
	slog.Debug("ACP Authenticate", "method_id", params.MethodId)

	if params.MethodId == "" {
		return acp.AuthenticateResponse{}, acp.NewInvalidParams("methodId is required")
	}

	if params.MethodId != authMethodLocal {
		return acp.AuthenticateResponse{}, acp.NewInvalidParams(fmt.Sprintf("unsupported auth method %q", params.MethodId))
	}

	return acp.AuthenticateResponse{}, nil
}

// NewSession creates a new Star session.
func (a *Agent) NewSession(ctx context.Context, params acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	slog.Info("ACP NewSession", "cwd", params.Cwd)

	if !filepath.IsAbs(params.Cwd) {
		return acp.NewSessionResponse{}, acp.NewInvalidParams("cwd must be an absolute path")
	}

	sess, err := a.app.Sessions.Create(ctx, "ACP Session")
	if err != nil {
		return acp.NewSessionResponse{}, err
	}

	a.sessionModes.Set(sess.ID, modeAsk)

	// Stop any previous sink for this session before creating a new one.
	if prev, ok := a.sinks.Take(sess.ID); ok {
		prev.Stop()
	}

	// Create and start the event sink to stream updates to this session.
	// Use a background context since the sink needs to outlive the NewSession
	// request.
	sink := NewSink(context.Background(), a.conn, sess.ID, a.app.Store(), a.app.MCPManager)
	sink.Start(a.app.Messages, a.app.Permissions, a.app.Sessions)
	a.sinks.Set(sess.ID, sink)
	a.announcePresence(sess.ID)

	return acp.NewSessionResponse{
		SessionId: acp.SessionId(sess.ID),
		Modes:     a.buildSessionModeState(sess.ID),
	}, nil
}

// LoadSession loads an existing session to resume a previous conversation.
func (a *Agent) LoadSession(ctx context.Context, params acp.LoadSessionRequest) (acp.LoadSessionResponse, error) {
	sessionID := string(params.SessionId)
	slog.Info("ACP LoadSession", "session_id", sessionID)

	if !filepath.IsAbs(params.Cwd) {
		return acp.LoadSessionResponse{}, acp.NewInvalidParams("cwd must be an absolute path")
	}

	// Verify the session exists.
	session, err := a.app.Sessions.Get(ctx, sessionID)
	if err != nil {
		return acp.LoadSessionResponse{}, err
	}

	if _, ok := a.sessionModes.Get(session.ID); !ok {
		a.sessionModes.Set(session.ID, modeAsk)
	}

	// Stop any previous sink for this session before creating a new one.
	if prev, ok := a.sinks.Take(session.ID); ok {
		prev.Stop()
	}

	// Create and start the event sink for future updates.
	sink := NewSink(context.Background(), a.conn, session.ID, a.app.Store(), a.app.MCPManager)
	sink.Start(a.app.Messages, a.app.Permissions, a.app.Sessions)
	a.sinks.Set(session.ID, sink)
	a.announcePresence(session.ID)

	// Load and replay historical messages to the client.
	messages, err := a.app.Messages.List(ctx, sessionID)
	if err != nil {
		return acp.LoadSessionResponse{}, err
	}

	for _, msg := range messages {
		if err := a.replayMessage(ctx, sessionID, msg); err != nil {
			slog.Error("Failed to replay message", "message_id", msg.ID, "error", err)
		}
	}

	return acp.LoadSessionResponse{
		Modes:  a.buildSessionModeState(sessionID),
	}, nil
}

// ForkSession copies a session into a new session and returns the copy's
// id. It is the work behind the ACP `session/fork` call (see
// fork_bridge.go), and it runs the same fork as the terminal's Fork key and
// `star run --fork`, so Desktop makes the same copy and refuses in the same
// words (see internal/fork).
func (a *Agent) ForkSession(ctx context.Context, sourceSessionID string) (string, error) {
	stores := fork.New(a.app.Sessions, a.app.Messages)
	if coord := a.app.AgentCoordinator; coord != nil {
		stores = stores.WithMonitor(coord)
	}

	forked, err := fork.Thread(ctx, stores, sourceSessionID, "")
	if err != nil {
		return "", err
	}
	return forked.ID, nil
}

// SetSessionMode handles mode switching for ACP sessions.
func (a *Agent) SetSessionMode(ctx context.Context, params acp.SetSessionModeRequest) (acp.SetSessionModeResponse, error) {
	slog.Debug("ACP SetSessionMode", "session_id", params.SessionId, "mode_id", params.ModeId)

	sessionID := string(params.SessionId)
	if !a.sessionExists(ctx, sessionID) {
		return acp.SetSessionModeResponse{}, acp.NewInvalidParams(fmt.Sprintf("unknown session %q", sessionID))
	}
	if !isSupportedMode(params.ModeId) {
		return acp.SetSessionModeResponse{}, acp.NewInvalidParams(fmt.Sprintf("unsupported mode %q", params.ModeId))
	}

	a.sessionModes.Set(sessionID, params.ModeId)

	if a.conn != nil {
		update := acp.SessionUpdate{
			CurrentModeUpdate: &acp.SessionCurrentModeUpdate{
				CurrentModeId: params.ModeId,
				SessionUpdate: "current_mode_update",
			},
		}
		if err := a.conn.SessionUpdate(ctx, acp.SessionNotification{
			SessionId: params.SessionId,
			Update:    update,
		}); err != nil {
			return acp.SetSessionModeResponse{}, fmt.Errorf("failed to send current mode update: %w", err)
		}
	}

	return acp.SetSessionModeResponse{}, nil
}

// SetSessionModel switches the preferred model for an ACP session.
func (a *Agent) SetSessionModel(ctx context.Context, sessionID, modelID string) error {
	_, err := a.applyModel(ctx, sessionID, modelID)
	return err
}

func (a *Agent) applyModel(ctx context.Context, sessionID, modelID string) (string, error) {
	slog.Info("ACP SetSessionModel", "session_id", sessionID, "model_id", modelID)

	if !a.sessionExists(ctx, sessionID) {
		return "", acp.NewInvalidParams(fmt.Sprintf("unknown session %q", sessionID))
	}

	// Parse model ID (format: "provider:model").
	parts := strings.SplitN(modelID, ":", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", acp.NewInvalidParams(fmt.Sprintf("invalid model ID format %q: expected provider:model", modelID))
	}
	providerID, model := parts[0], parts[1]

	// Validate that the model exists.
	cfg := a.app.Config()
	if cfg.GetModel(providerID, model) == nil {
		return "", acp.NewInvalidParams(fmt.Sprintf("model %q not found for provider %q", model, providerID))
	}

	// Check if the agent is busy.
	if err := a.requireCoordinator(); err != nil {
		return "", err
	}
	if a.app.AgentCoordinator.IsBusy() {
		return "", fmt.Errorf("agent is busy, cannot switch models")
	}

	// Update the preferred model in config.
	selectedModel := config.SelectedModel{
		Provider: providerID,
		Model:    model,
	}
	if err := a.app.Store().UpdatePreferredModel(config.ScopeGlobal, config.SelectedModelTypeLarge, selectedModel); err != nil {
		return "", fmt.Errorf("failed to update preferred model: %w", err)
	}

	// Apply the model change to the agent.
	if err := a.app.UpdateAgentModel(ctx); err != nil {
		return "", fmt.Errorf("failed to apply model change: %w", err)
	}

	slog.Info("ACP SetSessionModel completed", "provider", providerID, "model", model)
	return providerID + ":" + model, nil
}

// SetSessionConfigOption supports model selection through the v1 config-option
// protocol, which replaced the session model state fields.
func (a *Agent) SetSessionConfigOption(ctx context.Context, params acp.SetSessionConfigOptionRequest) (acp.SetSessionConfigOptionResponse, error) {
	if params.ValueId == nil {
		return acp.SetSessionConfigOptionResponse{}, acp.NewInvalidParams("only select options are supported")
	}
	value := string(params.ValueId.Value)
	value = strings.Replace(value, "/", ":", 1)
	if _, err := a.applyModel(ctx, string(params.ValueId.SessionId), value); err != nil {
		return acp.SetSessionConfigOptionResponse{}, err
	}
	return acp.SetSessionConfigOptionResponse{}, nil
}

// Logout is a no-op: Star's local ACP process has no account to sign out of.
func (a *Agent) Logout(ctx context.Context, params acp.LogoutRequest) (acp.LogoutResponse, error) {
	return acp.LogoutResponse{}, nil
}

// CloseSession stops the session sink and withdraws Desktop presence.
func (a *Agent) CloseSession(ctx context.Context, params acp.CloseSessionRequest) (acp.CloseSessionResponse, error) {
	id := string(params.SessionId)
	if sink, ok := a.sinks.Take(id); ok {
		sink.Stop()
	}
	a.withdrawPresence(id)
	return acp.CloseSessionResponse{}, nil
}

// DeleteSession is not offered by Star's Desktop ACP server.
func (a *Agent) DeleteSession(ctx context.Context, params acp.DeleteSessionRequest) (acp.DeleteSessionResponse, error) {
	return acp.DeleteSessionResponse{}, acp.NewInvalidParams("session delete is not supported")
}

// ListSessions is not offered by Star's Desktop ACP server.
func (a *Agent) ListSessions(ctx context.Context, params acp.ListSessionsRequest) (acp.ListSessionsResponse, error) {
	return acp.ListSessionsResponse{}, acp.NewInvalidParams("session list is not supported")
}

// ResumeSession is not offered by Star's Desktop ACP server; use LoadSession.
func (a *Agent) ResumeSession(ctx context.Context, params acp.ResumeSessionRequest) (acp.ResumeSessionResponse, error) {
	return acp.ResumeSessionResponse{}, acp.NewInvalidParams("session resume is not supported")
}

// Prompt handles a prompt request by running the agent.
func (a *Agent) Prompt(ctx context.Context, params acp.PromptRequest) (acp.PromptResponse, error) {
	slog.Info("ACP Prompt", "session_id", params.SessionId)

	sessionID := string(params.SessionId)
	if !a.sessionExists(ctx, sessionID) {
		return acp.PromptResponse{}, acp.NewInvalidParams(fmt.Sprintf("unknown session %q", sessionID))
	}

	// Extract text and attachments from content blocks.
	prompt, attachments := extractPromptContent(params.Prompt)

	if prompt == "" {
		return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
	}

	// Check for slash commands before sending to the agent.
	if strings.HasPrefix(prompt, "/") {
		if resp, handled := a.handleCommand(ctx, string(params.SessionId), prompt); handled {
			return resp, nil
		}
	}

	// Run the agent.
	if err := a.requireCoordinator(); err != nil {
		return acp.PromptResponse{}, err
	}
	a.announcePresence(sessionID)
	result, err := a.app.AgentCoordinator.Run(ctx, string(params.SessionId), prompt, attachments...)
	if err != nil {
		// Permission denials no longer surface as errors here: tools return
		// a "permission denied" tool response (see
		// tools.NewPermissionDeniedResponse) that the model handles inline,
		// so the agent turn ends normally rather than erroring out.
		//
		// Context cancellation means the user cancelled the request.
		if errors.Is(err, context.Canceled) {
			return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, nil
		}
		// Other errors are actual errors. Also surface the failure as a
		// visible agent message: some clients swallow prompt-request
		// errors, which would otherwise leave the user staring at a turn
		// that looks hung.
		a.sendCommandResponse(ctx, sessionID, describeProviderError(err))
		return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, err
	}

	// Map the agent's finish reason to an ACP stop reason.
	if result != nil && result.Response.FinishReason == fantasy.FinishReasonLength {
		return acp.PromptResponse{StopReason: acp.StopReasonMaxTokens}, nil
	}

	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, nil
}

// extractPromptContent processes ACP content blocks into a prompt string and
// attachments. Text blocks are concatenated into the prompt. Resource,
// ResourceLink, and Image blocks are converted to message.Attachment values
// that the agent coordinator can forward to the LLM.
func extractPromptContent(blocks []acp.ContentBlock) (string, []message.Attachment) {
	var prompt string
	var attachments []message.Attachment

	for _, block := range blocks {
		switch {
		case block.Text != nil:
			prompt += block.Text.Text

		case block.Resource != nil:
			if att, ok := embeddedResourceToAttachment(block.Resource.Resource); ok {
				attachments = append(attachments, att)
			}

		case block.ResourceLink != nil:
			if att, ok := resourceLinkToAttachment(block.ResourceLink); ok {
				attachments = append(attachments, att)
			}

		case block.Image != nil:
			if att, ok := imageBlockToAttachment(block.Image); ok {
				attachments = append(attachments, att)
			}
		}
	}

	return prompt, attachments
}

// embeddedResourceToAttachment converts an ACP embedded resource to an
// attachment. Text resources are returned as text/* attachments; blob
// resources are base64-decoded into binary attachments.
func embeddedResourceToAttachment(res acp.EmbeddedResourceResource) (message.Attachment, bool) {
	if res.TextResourceContents != nil {
		mimeType := "text/plain"
		if res.TextResourceContents.MimeType != nil {
			mimeType = *res.TextResourceContents.MimeType
		}
		name := filenameFromURI(res.TextResourceContents.Uri)
		return message.Attachment{
			FilePath: uriToPath(res.TextResourceContents.Uri),
			FileName: name,
			MimeType: mimeType,
			Content:  []byte(res.TextResourceContents.Text),
		}, true
	}

	if res.BlobResourceContents != nil {
		data, err := base64.StdEncoding.DecodeString(res.BlobResourceContents.Blob)
		if err != nil {
			slog.Warn("Failed to decode blob resource", "uri", res.BlobResourceContents.Uri, "error", err)
			return message.Attachment{}, false
		}
		mimeType := "application/octet-stream"
		if res.BlobResourceContents.MimeType != nil {
			mimeType = *res.BlobResourceContents.MimeType
		}
		name := filenameFromURI(res.BlobResourceContents.Uri)
		return message.Attachment{
			FilePath: uriToPath(res.BlobResourceContents.Uri),
			FileName: name,
			MimeType: mimeType,
			Content:  data,
		}, true
	}

	return message.Attachment{}, false
}

// resourceLinkToAttachment resolves a resource link by reading the file from
// disk when the URI uses the file:// scheme. Non-file URIs are ignored.
func resourceLinkToAttachment(link *acp.ContentBlockResourceLink) (message.Attachment, bool) {
	path := uriToPath(link.Uri)
	if path == "" {
		slog.Debug("Skipping non-file resource link", "uri", link.Uri)
		return message.Attachment{}, false
	}

	data, err := os.ReadFile(path)
	if err != nil {
		slog.Warn("Failed to read resource link file", "path", path, "error", err)
		return message.Attachment{}, false
	}

	mimeType := "text/plain"
	if link.MimeType != nil {
		mimeType = *link.MimeType
	}

	return message.Attachment{
		FilePath: path,
		FileName: link.Name,
		MimeType: mimeType,
		Content:  data,
	}, true
}

// imageBlockToAttachment converts an ACP image content block to an attachment.
func imageBlockToAttachment(img *acp.ContentBlockImage) (message.Attachment, bool) {
	data, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil {
		slog.Warn("Failed to decode image data", "error", err)
		return message.Attachment{}, false
	}

	name := "image"
	if img.Uri != nil {
		name = filenameFromURI(*img.Uri)
	}

	return message.Attachment{
		FileName: name,
		MimeType: img.MimeType,
		Content:  data,
	}, true
}

// uriToPath extracts a filesystem path from a URI. It supports file:// URIs
// and bare absolute paths. Returns empty string for non-file URIs.
func uriToPath(uri string) string {
	if strings.HasPrefix(uri, "file://") {
		parsed, err := url.Parse(uri)
		if err != nil {
			return ""
		}
		p := parsed.Path
		if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
			// A file URI spells a drive letter as "/C:/dir/file"; the
			// leading slash is not part of the Windows path.
			p = filepath.FromSlash(p[1:])
		}
		return p
	}
	if filepathext.SmartIsAbs(uri) {
		return uri
	}
	return ""
}

// filenameFromURI extracts a display filename from a URI.
func filenameFromURI(uri string) string {
	parsed, err := url.Parse(uri)
	if err != nil {
		return filepath.Base(uri)
	}
	return filepath.Base(parsed.Path)
}

// Cancel handles cancellation of an in-flight prompt.
func (a *Agent) Cancel(ctx context.Context, params acp.CancelNotification) error {
	slog.Info("ACP Cancel", "session_id", params.SessionId)
	if err := a.requireCoordinator(); err != nil {
		return err
	}
	a.app.AgentCoordinator.Cancel(string(params.SessionId))
	return nil
}

// handleCommand checks if the prompt is a slash command and handles it.
// Returns the response and true if handled, otherwise returns an empty
// response and false.
func (a *Agent) handleCommand(ctx context.Context, sessionID, prompt string) (acp.PromptResponse, bool) {
	// Parse command name and args: "/command arg1 arg2".
	parts := strings.Fields(prompt)
	if len(parts) == 0 {
		return acp.PromptResponse{}, false
	}

	cmd := strings.TrimPrefix(parts[0], "/")
	args := parts[1:]

	var response string
	var err error

	switch cmd {
	case "toggle_thinking":
		response, err = a.cmdToggleThinking(ctx)
	case "set_reasoning_effort":
		response, err = a.cmdSetReasoningEffort(ctx, args)
	case "summarize":
		response, err = a.cmdSummarize(ctx, sessionID)
	default:
		// Not a recognized command; pass through to agent.
		return acp.PromptResponse{}, false
	}

	if err != nil {
		response = fmt.Sprintf("Error: %s", humanizeCommandError(err))
	}

	// Send the response as an agent text message.
	a.sendCommandResponse(ctx, sessionID, response)

	return acp.PromptResponse{StopReason: acp.StopReasonEndTurn}, true
}

// describeProviderError renders an agent-run failure as plain chat text,
// translating common provider failures (bad/expired keys, quota,
// connectivity) into actionable sentences instead of raw API errors.
func describeProviderError(err error) string {
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "401") || strings.Contains(msg, "unauthorized") || strings.Contains(msg, "invalid api key") || strings.Contains(msg, "incorrect api key"):
		return "Star couldn't complete that turn: the LLM provider rejected the API key (HTTP 401). Check that the key is set and valid."
	case strings.Contains(msg, "403") || strings.Contains(msg, "forbidden") || strings.Contains(msg, "authorization failed"):
		return "Star couldn't complete that turn: the LLM provider refused the request (HTTP 403). The API key is likely expired or not entitled for this model."
	case strings.Contains(msg, "429") || strings.Contains(msg, "rate limit") || strings.Contains(msg, "quota") || strings.Contains(msg, "insufficient"):
		return "Star couldn't complete that turn: the LLM provider rate-limited the request. Wait a bit and try again."
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "connection refused") || strings.Contains(msg, "no such host") || strings.Contains(msg, "network"):
		return "Star couldn't complete that turn: the LLM provider couldn't be reached. Check network connectivity and try again."
	}
	text := strings.TrimSpace(err.Error())
	if len(text) > 300 {
		text = text[:300] + "..."
	}
	return "Star couldn't complete that turn: " + text
}

// humanizeCommandError renders command failures for chat. ACP request
// errors stringify as a JSON blob by default; unwrap them so users see the
// message and detail instead.
func humanizeCommandError(err error) string {
	var reqErr *acp.RequestError
	if errors.As(err, &reqErr) && reqErr != nil {
		if len(reqErr.Data) > 0 {
			var s string
			if json.Unmarshal(reqErr.Data, &s) == nil && s != "" {
				return fmt.Sprintf("%s: %s", reqErr.Message, s)
			}
		}
		return reqErr.Message
	}
	return err.Error()
}

// sendCommandResponse sends a text response for a command to the ACP client.
func (a *Agent) sendCommandResponse(ctx context.Context, sessionID, text string) {
	update := acp.UpdateAgentMessageText(text)
	if err := a.conn.SessionUpdate(ctx, acp.SessionNotification{
		SessionId: acp.SessionId(sessionID),
		Update:    update,
	}); err != nil {
		slog.Error("Failed to send command response", "error", err)
	}
}

// cmdToggleThinking toggles thinking mode for Anthropic/Hyper reasoning models.
func (a *Agent) cmdToggleThinking(ctx context.Context) (string, error) {
	cfg := a.app.Config()
	agentCfg := cfg.Agents[config.AgentCoder]

	// Validate that the current model supports thinking toggle.
	providerCfg := cfg.GetProviderForModel(agentCfg.Model)
	model := cfg.GetModelByType(agentCfg.Model)
	if providerCfg == nil || model == nil {
		return "", fmt.Errorf("could not determine current model configuration")
	}

	if !model.CanReason() {
		return "", fmt.Errorf("current model does not support reasoning")
	}

	// Thinking toggle is only for Anthropic/Hyper models.
	if providerCfg.Type != catwalk.TypeMessages && providerCfg.Type != catwalk.Type(hyper.Name) {
		return "", fmt.Errorf("toggle_thinking is only supported for Anthropic models; use /set_reasoning_effort for other providers")
	}

	currentModel := cfg.Models[agentCfg.Model]
	currentModel.Think = !currentModel.Think

	if err := a.app.Store().UpdatePreferredModel(config.ScopeGlobal, agentCfg.Model, currentModel); err != nil {
		return "", fmt.Errorf("failed to update model config: %w", err)
	}

	// Apply the change to the agent.
	if err := a.app.UpdateAgentModel(ctx); err != nil {
		return "", fmt.Errorf("failed to apply model change: %w", err)
	}

	if currentModel.Think {
		return "Extended thinking enabled.", nil
	}
	return "Extended thinking disabled.", nil
}

// cmdSummarize triggers session summarization.
func (a *Agent) cmdSummarize(ctx context.Context, sessionID string) (string, error) {
	if err := a.requireCoordinator(); err != nil {
		return "", err
	}
	if err := a.app.AgentCoordinator.Summarize(ctx, sessionID, ""); err != nil {
		return "", fmt.Errorf("summarization failed: %w", err)
	}
	return "Session summarized successfully.", nil
}

// cmdSetReasoningEffort sets the reasoning effort level for OpenAI-style models.
func (a *Agent) cmdSetReasoningEffort(ctx context.Context, args []string) (string, error) {
	cfg := a.app.Config()
	agentCfg := cfg.Agents[config.AgentCoder]
	model := cfg.GetModelByType(agentCfg.Model)

	if model == nil || len(model.ReasoningEffortLevels()) == 0 {
		return "", fmt.Errorf("current model does not support reasoning effort levels")
	}

	if len(args) == 0 {
		currentModel := cfg.Models[agentCfg.Model]
		current := currentModel.ReasoningEffort
		if current == "" {
			current = "default"
		}
		return fmt.Sprintf("Current reasoning effort: %s\nAvailable levels: %s",
			current, strings.Join(model.ReasoningEffortLevels(), ", ")), nil
	}

	effort := strings.ToLower(args[0])

	// Validate the effort level.
	valid := false
	for _, level := range model.ReasoningEffortLevels() {
		if strings.EqualFold(level, effort) {
			effort = level // Use the canonical casing.
			valid = true
			break
		}
	}
	if !valid {
		return "", fmt.Errorf("invalid reasoning effort %q; valid levels: %s",
			effort, strings.Join(model.ReasoningEffortLevels(), ", "))
	}

	currentModel := cfg.Models[agentCfg.Model]
	currentModel.ReasoningEffort = effort

	if err := a.app.Store().UpdatePreferredModel(config.ScopeGlobal, agentCfg.Model, currentModel); err != nil {
		return "", fmt.Errorf("failed to update model config: %w", err)
	}

	if err := a.app.UpdateAgentModel(ctx); err != nil {
		return "", fmt.Errorf("failed to apply model change: %w", err)
	}

	return fmt.Sprintf("Reasoning effort set to %q.", effort), nil
}

// replayMessage sends a historical message to the client via session updates.
func (a *Agent) replayMessage(ctx context.Context, sessionID string, msg message.Message) error {
	for _, part := range msg.Parts {
		update := a.translateHistoryPart(msg.Role, part)
		if update == nil {
			continue
		}

		if err := a.conn.SessionUpdate(ctx, acp.SessionNotification{
			SessionId: acp.SessionId(sessionID),
			Update:    *update,
		}); err != nil {
			return err
		}
	}
	return nil
}

// translateHistoryPart converts a message part to an ACP session update for
// history replay. Unlike streaming updates, this sends full content rather
// than deltas.
func (a *Agent) translateHistoryPart(role message.MessageRole, part message.ContentPart) *acp.SessionUpdate {
	switch p := part.(type) {
	case message.TextContent:
		if p.Text == "" {
			return nil
		}
		var update acp.SessionUpdate
		if role == message.User {
			update = acp.UpdateUserMessageText(p.Text)
		} else {
			update = acp.UpdateAgentMessageText(p.Text)
		}
		return &update

	case message.ReasoningContent:
		if p.Thinking == "" {
			return nil
		}
		update := acp.UpdateAgentThoughtText(p.Thinking)
		return &update

	case message.ToolCall:
		// For history replay, send the tool call as completed with full input.
		opts := []acp.ToolCallStartOpt{
			acp.WithStartStatus(acp.ToolCallStatusCompleted),
			acp.WithStartKind(toolKind(p.Name)),
		}
		if input := parseToolInput(p.Input); input != nil {
			if input.Path != "" {
				opts = append(opts, acp.WithStartLocations([]acp.ToolCallLocation{{Path: input.Path}}))
			}
			opts = append(opts, acp.WithStartRawInput(input.Raw))
		}
		title := p.Name
		if input := parseToolInput(p.Input); input != nil && input.Title != "" {
			title = input.Title
		}
		update := acp.StartToolCall(acp.ToolCallId(p.ID), title, opts...)
		return &update

	case message.ToolResult:
		status := acp.ToolCallStatusCompleted
		if p.IsError {
			status = acp.ToolCallStatusFailed
		}
		content := []acp.ToolCallContent{acp.ToolContent(acp.TextBlock(p.Content))}
		update := acp.UpdateToolCall(
			acp.ToolCallId(p.ToolCallID),
			acp.WithUpdateStatus(status),
			acp.WithUpdateContent(content),
		)
		return &update

	default:
		return nil
	}
}

func (a *Agent) buildSessionModeState(sessionID string) *acp.SessionModeState {
	mode, ok := a.sessionModes.Get(sessionID)
	if !ok {
		mode = modeAsk
	}

	return &acp.SessionModeState{
		CurrentModeId:  mode,
		AvailableModes: append([]acp.SessionMode(nil), availableSessionModes...),
	}
}

func isSupportedMode(modeID acp.SessionModeId) bool {
	for _, mode := range availableSessionModes {
		if mode.Id == modeID {
			return true
		}
	}
	return false
}

func (a *Agent) sessionExists(ctx context.Context, sessionID string) bool {
	_, err := a.app.Sessions.Get(ctx, sessionID)
	return err == nil
}

// requireCoordinator reports whether the agent backend is ready to run
// turns. It is nil when Star has no LLM provider configured (app.New
// returns early in that case), so callers must guard instead of
// dereferencing AgentCoordinator directly.
func (a *Agent) requireCoordinator() error {
	if a.app == nil || a.app.AgentCoordinator == nil {
		return acp.NewInvalidParams("agent is not configured: no LLM provider is set up")
	}
	return nil
}

// Shutdown stops all active sinks.
func (a *Agent) Shutdown() {
	a.presenceMu.Lock()
	stop := a.presenceStop
	a.presenceStop = nil
	a.presenceMu.Unlock()
	if stop != nil {
		close(stop)
	}
	for id := range a.sinks.Seq2() {
		a.withdrawPresence(id)
	}
	for sink := range a.sinks.Seq() {
		sink.Stop()
	}
}

// enablePresence starts recording the sessions Star Desktop shows. The
// terminal reads those records so it does not repeat a notice Paseo, the
// desktop app, already sends. It runs once; the ACP server calls it before
// it accepts requests.
func (a *Agent) enablePresence() {
	a.presenceOnce.Do(func() {
		a.presenceMu.Lock()
		a.presenceDir = attention.Dir()
		stop := make(chan struct{})
		a.presenceStop = stop
		dir := a.presenceDir
		a.presenceMu.Unlock()

		go func() {
			ticker := time.NewTicker(attention.PresenceRefresh)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					for id := range a.sinks.Seq2() {
						attention.AnnounceDesktop(dir, id)
					}
				}
			}
		}()
	})
}

// announcePresence states that Star Desktop is showing sessionID. It does
// nothing until enablePresence ran, so tests and other embedders write
// nothing.
func (a *Agent) announcePresence(sessionID string) {
	a.presenceMu.Lock()
	dir := a.presenceDir
	a.presenceMu.Unlock()
	if dir == "" {
		return
	}
	attention.AnnounceDesktop(dir, sessionID)
}

// withdrawPresence states that Star Desktop no longer shows sessionID.
func (a *Agent) withdrawPresence(sessionID string) {
	a.presenceMu.Lock()
	dir := a.presenceDir
	a.presenceMu.Unlock()
	if dir == "" {
		return
	}
	attention.WithdrawDesktop(dir, sessionID)
}
