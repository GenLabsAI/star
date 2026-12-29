// Package cloud is a client for the Deca Agent Jobs API.
//
// RunCloudSession drives one cloud turn end to end: it creates a cloud
// ACP session, relays ACP frames, and translates them into the same
// message-store writes the local coordinator makes (assistant text,
// tool-call parts, tool-result messages, finish markers). The TUI
// renders those writes through its normal pipeline, so a cloud turn
// looks exactly like a local one.
package cloud

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/agent/notify"
	"github.com/charmbracelet/crush/internal/handoff"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/coder/acp-go-sdk"
	"github.com/coder/websocket"
)

// promptResultID is the JSON-RPC id the runner uses for session/prompt.
const promptResultID = 3

// cloudProjectKey derives the memory project key from a repository:
// host/owner/name, lowercased. Empty when the turn has no repository.
func cloudProjectKey(repo Repo) string {
	if !repo.Known() {
		return ""
	}
	return strings.ToLower(repo.Host + "/" + repo.FullName())
}

// acpInitFrame is the session config frame sent to the cloud runner. It
// carries the model, git and memory credentials, plus the repository
// brief, over the relay only.
func (o RunOptions) acpInitFrame(sessionID string) map[string]any {
	frame := map[string]any{
		"type":        "acp_init",
		"model":       o.Model,
		"base_url":    o.ModelBaseURL,
		"api_key":     o.ModelAPIKey,
		"git_token":   o.GitToken,
		"repo_url":    o.Repo.URL,
		"repo_branch": o.Repo.Branch,
		"repo_commit": o.Repo.Commit,
		// Same id as the chat_session_id above: the bridge persists and
		// resumes its conversation under this key.
		"resume_key":         sessionID,
		"setup_script":       o.SetupScript,
		"setup_hash":         o.SetupHash,
		"resume_script":      o.ResumeScript,
		"memory_token":       o.MemoryToken,
		"memory_project_key": o.MemoryProjectKey,
		"memory_api_base":    o.MemoryAPIBase,
	}
	if o.ThreadID != "" {
		frame["thread_id"] = o.ThreadID
	}
	if o.RunToken != "" {
		frame["run_token"] = o.RunToken
	}
	harness, antModel, antBaseURL, antKey, oauth := o.claudeHarnessFields()
	if harness != "" {
		frame["harness"] = harness
	}
	if antKey != "" {
		frame["anthropic_api_key"] = antKey
	}
	if oauth != "" {
		frame["claude_code_oauth_token"] = oauth
	}
	if antBaseURL != "" {
		frame["anthropic_base_url"] = antBaseURL
	}
	if antModel != "" {
		frame["anthropic_model"] = antModel
	}
	return frame
}

// isClaudeCloudSelection reports whether the selected session model is an
// Anthropic/Claude pick. The built-in Anthropic provider, any provider
// named Claude, and any model whose id starts with "claude" count.
func isClaudeCloudSelection(provider, model string) bool {
	p := strings.ToLower(strings.TrimSpace(provider))
	m := strings.ToLower(strings.TrimSpace(model))
	if p == "anthropic" || strings.Contains(p, "claude") {
		return true
	}
	return strings.HasPrefix(m, "claude")
}

// claudeHarnessFields resolves what a Claude turn sends in acp_init and in
// the cloud ACP session request. Explicit fields win; otherwise a Claude
// model/provider selection turns on the claude-code harness and reuses the
// model, base URL, and API key already resolved from that provider.
func (o RunOptions) claudeHarnessFields() (harness, model, baseURL, apiKey, oauth string) {
	harness = strings.TrimSpace(o.Harness)
	model = o.AnthropicModel
	baseURL = o.AnthropicBaseURL
	apiKey = o.AnthropicAPIKey
	oauth = o.ClaudeCodeOAuthToken
	if harness == "" && isClaudeCloudSelection(o.DisplayProvider, o.DisplayModel) {
		harness = "claude-code"
	}
	if harness != "claude-code" {
		return harness, model, baseURL, apiKey, oauth
	}
	if model == "" {
		model = o.DisplayModel
		if model == "" {
			model = o.Model
		}
	}
	if baseURL == "" {
		baseURL = o.ModelBaseURL
		if baseURL == "" {
			baseURL = "https://api.anthropic.com"
		}
	}
	if apiKey == "" {
		apiKey = o.ModelAPIKey
	}
	return harness, model, baseURL, apiKey, oauth
}

// relayReadLimit caps one relay frame. The websocket library defaults to 32
// KiB, which is smaller than a single base64 screenshot, so an agent that
// sends an image would kill the turn before the frame could be decoded. 16 MiB
// holds a full-page screenshot at any sane resolution; anything larger is not
// a picture the transcript should swallow whole.
const relayReadLimit = 16 << 20

// initTimeout bounds the wait for the runner's initialize reply. A
// healthy runner answers instantly (no model call); silence means its
// socket is dead even if the server believed it live.
const initTimeout = 45 * time.Second

// handoffInitTimeout bounds the wait for initialize when the turn carries a
// moved tree. The runner runs the handoff setup script (clone, fetch the
// bundle branch, apply the tree) before it answers initialize, so the reply
// takes as long as that setup instead of arriving instantly.
const handoffInitTimeout = 12 * time.Minute

// errInitTimeout marks a runner that never answered initialize, so
// the caller can cancel it and recreate the session once.
var errInitTimeout = errors.New("Cloud runner did not answer initialize")

// errRunnerNotReady means no readiness frame arrived in time; the caller
// proceeds anyway so a runner without the handshake still works.
var errRunnerNotReady = errors.New("cloud runner did not announce readiness")

// RunOptions configures one cloud turn.
type RunOptions struct {
	// BaseURL is the Agent Jobs API base, e.g. https://<genlabsapi-host>.
	BaseURL string
	// UserToken is the Bearer user key (DECA_API_KEY).
	UserToken string
	// DisplayModel and DisplayProvider label the assistant message,
	// mirroring what the local coordinator records.
	DisplayModel    string
	DisplayProvider string
	// Model, ModelBaseURL, ModelAPIKey tell the cloud runner where to
	// get inference from. They come from the environment
	// (DECA_MODEL, DECA_MODEL_BASE_URL, DECA_MODEL_API_KEY) so secrets
	// stay out of files and logs.
	Model        string
	ModelBaseURL string
	ModelAPIKey  string
	// Harness selects the cloud worker. Empty uses the sealed bridge;
	// "claude-code" runs the Claude Code harness. The Anthropic fields
	// travel in acp_init and configure the Claude Code process.
	Harness              string
	AnthropicAPIKey      string
	ClaudeCodeOAuthToken string
	AnthropicBaseURL     string
	AnthropicModel       string
	// GitToken is the push credential for the cloud runner, so the cloud
	// agent reaches the same repositories this machine does. It comes from
	// DECA_GIT_TOKEN when set, otherwise from the token local git already
	// holds (see FindGitHubToken). It travels Star -> relay -> runner over
	// WSS and is never written to files or logs.
	GitToken string
	// Repo is the repository this turn works on: the workspace's origin,
	// or a repository the task names explicitly. Its brief travels with
	// the prompt so the cloud agent clones the right code.
	Repo Repo
	// MCPServers are the local session's MCP servers, forwarded in the
	// ACP session/new request so the cloud agent has the same tools.
	MCPServers []MCPServer
	// SetupScript and ResumeScript are the project's orb lifecycle
	// hooks (.agents/setup runs once on fresh orbs, .agents/resume
	// runs on every wake-up). They travel in the session config frame
	// and run on the ephemeral runner, never locally. SetupHash keys
	// the snapshot cache so unchanged environments restore fast.
	SetupScript  string
	SetupHash    string
	ResumeScript string
	// Transcript, when set, is the conversation that travelled with a
	// moved thread. It rides ahead of the brief on the first cloud turn
	// after /cloud, and is empty on every turn after that.
	Transcript string
	// Handoff, when set, names a published working-tree bundle that the
	// cloud machine applies before the first model step. It also changes
	// the repo brief: the local changes were not dropped, they travelled.
	Handoff *handoff.CloudRef
	// Pricing is the selected model's price per million tokens, when the
	// local config carries it. Empty means the gateway is asked instead.
	Pricing Pricing
	// Memory is the same 16-note / 2.5 KB index the local prompt gets. It
	// travels in a labelled <project_memory> block so the cloud agent
	// starts informed with no API call.
	Memory string
	// MemoryToken, MemoryProjectKey and MemoryAPIBase are filled from the
	// session-create response and forwarded to the runner next to the git
	// token. The token is short-lived, bound to one user and one project.
	MemoryToken      string
	MemoryProjectKey string
	MemoryAPIBase    string
	// ThreadID is the account thread this turn writes to, and RunToken is
	// the deca_run_ token minted for its run. The token reaches only that
	// thread's events and runs, so the cloud machine can append to the
	// transcript without a user credential.
	ThreadID string
	RunID    string
	RunToken string
	// ReportUsage records what the turn consumed so a cloud turn moves the
	// session's token and cost meter exactly like a local one.
	ReportUsage func(Usage, float64)
	// OnCloudSession, when set, receives the cloud ACP session id this
	// turn runs on, so the caller can record where the session is
	// attached. It is called once per created (or recreated) runner.
	OnCloudSession func(cloudSessionID string)
}

// RunOptionsFromEnv builds RunOptions from the environment. The model
// trio (DECA_MODEL, DECA_MODEL_BASE_URL, DECA_MODEL_API_KEY) is the
// headless fallback: callers with a selected session model (the TUI)
// fill any gaps from the selected provider's credentials first, so the
// model picker decides what the cloud runner calls. The API base
// defaults to the prod host; only a user credential is required here.
func RunOptionsFromEnv(displayModel, displayProvider string) (RunOptions, error) {
	opts := RunOptions{
		BaseURL:         APIBaseURL(),
		UserToken:       os.Getenv("DECA_API_KEY"),
		DisplayModel:    displayModel,
		DisplayProvider: displayProvider,
		Model:           strings.TrimSpace(os.Getenv("DECA_MODEL")),
		ModelBaseURL:    strings.TrimSpace(os.Getenv("DECA_MODEL_BASE_URL")),
		ModelAPIKey:     os.Getenv("DECA_MODEL_API_KEY"),
		GitToken:        os.Getenv("DECA_GIT_TOKEN"),
	}
	if opts.UserToken == "" && sessionID() == "" {
		return opts, fmt.Errorf("Cloud mode needs a GenLabs sign-in: run `star login`, or set DECA_API_KEY")
	}
	// Hand the cloud runner this machine's GitHub access, so a cloud agent
	// can push and pull what local git already can. The token stays in
	// memory and travels only in the session config frame.
	if opts.GitToken == "" {
		if token := FindGitHubToken(context.Background()); token.Available() {
			opts.GitToken = token.Token
			slog.Debug("Cloud run will use a GitHub token", "source", token.Source)
		}
	}
	return opts, nil
}

// NeedsModel reports whether the model trio is incomplete: the caller
// must fill it (e.g. from the selected session model) before starting
// a cloud turn.
func (o RunOptions) NeedsModel() bool {
	if o.Harness == "claude-code" || (o.Harness == "" && isClaudeCloudSelection(o.DisplayProvider, o.DisplayModel)) {
		// The Claude worker can read the credential from the API host
		// when the client does not hold one. It only needs the model name.
		return o.DisplayModel == "" && o.AnthropicModel == ""
	}
	return o.Model == "" || o.ModelBaseURL == "" || o.ModelAPIKey == ""
}

// Detached reports whether the server owns this turn's transcript and
// run state. That needs both the account thread and its run.
func (o RunOptions) Detached() bool {
	return o.ThreadID != "" && o.RunID != ""
}

func (o RunOptions) acpTarget() ACPSessionTarget {
	return ACPSessionTarget{
		Detached: o.Detached(),
		ThreadID: o.ThreadID,
		RunID:    o.RunID,
		Model:    o.DisplayModel,
		Provider: o.DisplayProvider,
	}
}

// hookFileLimit caps how much of a lifecycle hook script travels to
// the runner inside the session config frame.
const hookFileLimit = 64 << 10

// AgentHookScripts reads the orb lifecycle hooks for a project: the
// .agents/setup script (fresh orbs) and the .agents/resume script
// (every wake-up). Missing files mean no hooks. The setup hash lets
// the runner skip straight to a matching snapshot when the
// environment has not changed.
func AgentHookScripts(projectDir string) (setup, setupHash, resume string) {
	read := func(name string) string {
		if projectDir == "" {
			return ""
		}
		data, err := os.ReadFile(filepath.Join(projectDir, ".agents", name))
		if err != nil || len(data) == 0 {
			return ""
		}
		if len(data) > hookFileLimit {
			data = data[:hookFileLimit]
		}
		return string(data)
	}
	setup = read("setup")
	if setup != "" {
		sum := sha256.Sum256([]byte(setup))
		setupHash = hex.EncodeToString(sum[:])
	}
	resume = read("resume")
	return setup, setupHash, resume
}

// RunCloudSession runs one cloud turn for a Star session: it stores the
// user message, streams the cloud agent's ACP frames into the message
// store, then publishes the terminal RunComplete the TUI uses to retire
// the turn. It returns when the turn ends or ctx is canceled.
func (c *Client) RunCloudSession(ctx context.Context, msgs message.Service, runCompletions *pubsub.Broker[notify.RunComplete], starSessionID, prompt string, attachments []message.Attachment, opts RunOptions) error {
	if msgs == nil {
		return fmt.Errorf("Cloud mode needs the local message store")
	}

	// Store the user message first so the pending echo is replaced by
	// the stored message, exactly like a local turn.
	userParts := []message.ContentPart{message.TextContent{Text: prompt}}
	for _, a := range attachments {
		userParts = append(userParts, message.BinaryContent{Path: a.FilePath, MIMEType: a.MimeType, Data: a.Content})
	}
	if _, err := msgs.Create(ctx, starSessionID, message.CreateMessageParams{Role: message.User, Parts: userParts}); err != nil {
		return fmt.Errorf("Failed to store prompt: %w", err)
	}

	// Star's own chat session id travels as the cloud chat id (the same
	// chat_session_id the jobs API uses on the classic runner path), so
	// the runner's stashed state is keyed by chat, not by turn.
	projectKey := cloudProjectKey(opts.Repo)
	sessionInfo, err := c.CreateACPSessionWithInfo(ctx, starSessionID, projectKey, opts.acpTarget())
	if err != nil {
		return err
	}
	cloudSessionID, relayURL, reused := sessionInfo.SessionID, sessionInfo.RelayURL, sessionInfo.Reused
	opts.MemoryToken = sessionInfo.MemoryToken
	opts.MemoryProjectKey = sessionInfo.MemoryProjectKey
	if opts.MemoryProjectKey == "" {
		opts.MemoryProjectKey = projectKey
	}
	if opts.MemoryAPIBase == "" {
		opts.MemoryAPIBase = c.baseURL
	}
	slog.Info("Cloud session created", "cloudSession", cloudSessionID)
	if opts.OnCloudSession != nil {
		opts.OnCloudSession(cloudSessionID)
	}

	blocks := PromptBlocks(WirePrompt(prompt, opts), attachments)
	turn := newCloudTurn(msgs, starSessionID, opts)
	turnErr := c.relayTurn(ctx, turn, relayURL, blocks, relayStart{})
	if errors.Is(turnErr, errInitTimeout) && reused {
		// The server believed a runner was live, but it never answered:
		// its socket is a corpse. Cancel it so it cannot attract more
		// turns, then run once more on a fresh job — which restores the
		// chat stash, so no history is lost.
		slog.Warn("Cloud reused runner did not answer; replacing it", "cloudSession", cloudSessionID)
		_ = c.DeleteSession(ctx, cloudSessionID)
		if sessionInfo, err = c.CreateACPSessionWithInfo(ctx, starSessionID, projectKey, opts.acpTarget()); err != nil {
			turnErr = err
		} else {
			cloudSessionID, relayURL, reused = sessionInfo.SessionID, sessionInfo.RelayURL, sessionInfo.Reused
			turn.opts.MemoryToken = sessionInfo.MemoryToken
			turn.opts.MemoryProjectKey = sessionInfo.MemoryProjectKey
			if turn.opts.MemoryProjectKey == "" {
				turn.opts.MemoryProjectKey = projectKey
			}
			slog.Info("Cloud session recreated", "cloudSession", cloudSessionID, "reused", reused)
			if opts.OnCloudSession != nil {
				opts.OnCloudSession(cloudSessionID)
			}
			turnErr = c.relayTurn(ctx, turn, relayURL, blocks, relayStart{})
		}
	}

	// A picture the agent sent but never referenced still belongs in the
	// transcript, so link it before the turn closes.
	turn.showUnlinkedImages()
	// Tell the user where the work lives and how to publish it. Changes
	// stay on the orb by design: nothing is copied back to this machine.
	if turnErr == nil && ctx.Err() == nil {
		turn.noteRepoReady()
	}

	finalizeCtx := context.Background()
	switch {
	case ctx.Err() != nil:
		turn.finish(message.FinishReasonCanceled, "User canceled request")
	case turnErr != nil:
		turn.finish(message.FinishReasonError, PlainError(turnErr))
	default:
		turn.finish(message.FinishReasonEndTurn, "")
	}

	if runCompletions != nil {
		rc := notify.RunComplete{SessionID: starSessionID, Cancelled: ctx.Err() != nil}
		if turnErr != nil && ctx.Err() == nil {
			rc.Error = PlainError(turnErr)
		}
		runCompletions.PublishMustDeliver(finalizeCtx, pubsub.UpdatedEvent, rc)
	}
	return turnErr
}

// ErrCloudTurnGone reports a turn whose cloud session no longer exists, so
// re-attaching cannot continue it.
var ErrCloudTurnGone = errors.New("the cloud turn is no longer running on the cloud machine")

// ResumeCloudSession re-attaches to a cloud turn this machine started and
// streams the frames its transcript has not applied yet. When the app
// closes, the bridge pauses the turn and keeps every frame; this call asks
// for everything after since, so the turn continues where it stopped and
// runs to its end. It returns once the turn ends or ctx is canceled.
func (c *Client) ResumeCloudSession(ctx context.Context, msgs message.Service, runCompletions *pubsub.Broker[notify.RunComplete], starSessionID string, since int64, opts RunOptions) error {
	if msgs == nil {
		return fmt.Errorf("Cloud mode needs the local message store")
	}
	projectKey := cloudProjectKey(opts.Repo)
	session, err := c.CreateACPSessionWithInfo(ctx, starSessionID, projectKey, opts.acpTarget())
	if err != nil {
		return err
	}
	if !session.Reused {
		// The server had no live session for this chat: the machine is
		// gone, so there is nothing to re-attach to and no frames to come.
		_ = c.DeleteSession(ctx, session.SessionID)
		return ErrCloudTurnGone
	}
	slog.Info("Re-attaching to a live cloud turn", "cloudSession", session.SessionID, "since", since)
	opts.MemoryToken = session.MemoryToken
	opts.MemoryProjectKey = session.MemoryProjectKey
	if opts.MemoryProjectKey == "" {
		opts.MemoryProjectKey = projectKey
	}
	if opts.MemoryAPIBase == "" {
		opts.MemoryAPIBase = c.baseURL
	}

	turn := newCloudTurn(msgs, starSessionID, opts)
	turnErr := c.relayTurn(ctx, turn, session.RelayURL, nil, relayStart{seq: since, prompted: true})
	turn.showUnlinkedImages()

	finalizeCtx := context.Background()
	switch {
	case ctx.Err() != nil:
		turn.finish(message.FinishReasonCanceled, "User canceled request")
	case turnErr != nil:
		turn.finish(message.FinishReasonError, PlainError(turnErr))
	default:
		turn.finish(message.FinishReasonEndTurn, "")
	}
	if runCompletions != nil {
		rc := notify.RunComplete{SessionID: starSessionID, Cancelled: ctx.Err() != nil}
		if turnErr != nil && ctx.Err() == nil {
			rc.Error = PlainError(turnErr)
		}
		runCompletions.PublishMustDeliver(finalizeCtx, pubsub.UpdatedEvent, rc)
	}
	return turnErr
}

// cloudTurn owns the assistant messages for one cloud turn. The local
// coordinator writes one assistant message per model step (text and
// tool calls, then a tool result, then the next assistant message), so
// the cloud translation does the same: a completed tool call closes the
// current assistant message and the next text or tool call opens a new
// one. That keeps transcripts, renderers, and compaction identical to a
// local run.
type cloudTurn struct {
	msgs      message.Service
	sessionID string
	opts      RunOptions
	assistant *message.Message
	// images saves the pictures the cloud agent sends and pairs them with
	// the Markdown references in its prose.
	images *imageStore
	// rawText is the unmodified text of the open assistant message and
	// textPart its index in that message, so an image arriving after the
	// prose can still turn its reference into a link.
	rawText  string
	textPart int
}

// newCloudTurn builds the translator for one turn, with an image store rooted
// at the session's cloud image directory.
func newCloudTurn(msgs message.Service, sessionID string, opts RunOptions) *cloudTurn {
	return &cloudTurn{
		msgs:      msgs,
		sessionID: sessionID,
		opts:      opts,
		images:    newImageStore(sessionID),
		textPart:  -1,
	}
}

// current returns the open assistant message, creating one if needed.
func (t *cloudTurn) current() (*message.Message, error) {
	if t.assistant != nil {
		return t.assistant, nil
	}
	msg, err := t.msgs.Create(context.Background(), t.sessionID, message.CreateMessageParams{
		Role:     message.Assistant,
		Parts:    []message.ContentPart{},
		Model:    t.opts.DisplayModel,
		Provider: t.opts.DisplayProvider,
	})
	if err != nil {
		return nil, fmt.Errorf("Failed to create assistant message: %w", err)
	}
	t.assistant = &msg
	return t.assistant, nil
}

// finish closes the open assistant message with a terminal reason.
func (t *cloudTurn) finish(reason message.FinishReason, detail string) {
	if t.assistant == nil {
		return
	}
	msg := t.assistant
	msg.AddFinish(reason, detail, "")
	ctx := context.Background()
	if err := t.msgs.Update(ctx, *msg); err != nil {
		slog.Error("Failed to finalize cloud assistant message", "error", err)
	}
	if err := t.msgs.Flush(ctx, msg.ID); err != nil {
		slog.Error("Failed to flush cloud assistant message", "error", err)
	}
	t.assistant = nil
	t.rawText = ""
	t.textPart = -1
}

// relayStart is where a relay connection begins: the last frame already
// applied, and whether this chat's prompt has been sent. A fresh turn starts
// at zero with no prompt; a reopened app resumes past the frames its
// transcript already holds.
type relayStart struct {
	seq      int64
	prompted bool
}

// relayTurn performs the ACP leg over the relay as a reattachable stream:
// the bridge keeps the turn running and buffers every frame with a sequence
// number, so when this connection drops the turn keeps going, and the next
// connection asks for everything after the last sequence it applied. That is
// what makes a cloud turn watchable like a live broadcast: leave, come back,
// and the transcript continues exactly where it stopped.
func (c *Client) relayTurn(ctx context.Context, turn *cloudTurn, relayURL string, blocks []map[string]any, start relayStart) error {
	var (
		lastSeq           = start.seq
		epoch             string
		promptSent        = start.prompted
		backoff           = 500 * time.Millisecond
		cloudAgentSession = "cloud-1"
	)
	failures := 0

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		conn, resp, err := websocket.Dial(ctx, relayURL, nil)
		if err != nil {
			closeDialResponse(resp)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failures++
			// The user may be asleep while a turn runs: keep reconnecting
			// for as long as the turn is alive instead of giving up after a
			// fixed number of attempts.
			slog.Warn("Cloud relay dial failed; retrying", "attempt", failures, "error", err)
			if !sleepCtx(ctx, backoff) {
				return ctx.Err()
			}
			backoff = nextBackoff(backoff)
			continue
		}
		stream := newRelayStream(ctx, conn)
		slog.Info("Cloud relay stream open", "resume", promptSent, "since", lastSeq, "attempt", failures)
		resume := promptSent

		// process advances the replay cursor. It returns false for a frame
		// already applied (or a gap notice it has handled), so replayed
		// history is never written into the transcript twice.
		process := func(msg *rpcMsg) bool {
			if msg.Type == "acp_gap" {
				if missing := msg.Latest - lastSeq; missing > 0 {
					turn.noteGap(missing)
				}
				return false
			}
			if msg.Seq == 0 {
				return true
			}
			if epoch == "" {
				epoch = msg.Epoch
			}
			if msg.Epoch != "" && msg.Epoch != epoch {
				return false
			}
			if msg.Seq <= lastSeq {
				return false
			}
			if lastSeq != 0 && msg.Seq > lastSeq+1 {
				turn.noteGap(msg.Seq - lastSeq - 1)
			}
			lastSeq = msg.Seq
			failures = 0
			return true
		}

		waitResponse := func(id int, timeout time.Duration) (rpcMsg, error) {
			for {
				msg, rerr := stream.next(timeout)
				if rerr != nil {
					return rpcMsg{}, rerr
				}
				if !process(&msg) {
					if msg.Epoch != "" && msg.Epoch != epoch {
						return rpcMsg{}, fmt.Errorf("Cloud runner restarted mid-turn; the turn was lost")
					}
					continue
				}
				switch {
				case msg.Method == "exit":
					return rpcMsg{}, fmt.Errorf("Cloud runner exited before responding")
				case msg.Method == "session/update":
					if uerr := turn.apply(msg); uerr != nil {
						slog.Error("Failed to apply cloud update", "error", uerr)
					}
				case msg.Method == "" && fmt.Sprint(msg.ID) == fmt.Sprint(id):
					return msg, nil
				}
			}
		}

		if !resume {
			// The relay drops frames sent before the runner attaches, so
			// wait for its readiness frame before configuring it. Older
			// runners never send one; fall back after a short grace.
			if msg, rerr := stream.next(3 * time.Second); rerr == nil {
				process(&msg)
			} else if !errors.Is(rerr, errRunnerNotReady) && !errors.Is(rerr, context.DeadlineExceeded) {
				stream.close()
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if !sleepCtx(ctx, backoff) {
					return ctx.Err()
				}
				backoff = nextBackoff(backoff)
				continue
			}

			if err := stream.write(turn.opts.acpInitFrame(turn.sessionID)); err != nil {
				stream.close()
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if !sleepCtx(ctx, backoff) {
					return ctx.Err()
				}
				backoff = nextBackoff(backoff)
				continue
			}
			if err := stream.write(rpcMsg{
				JSONRPC: "2.0", ID: 1, Method: "initialize",
				Params: map[string]any{"protocolVersion": 1},
			}); err != nil {
				stream.close()
				if !sleepCtx(ctx, backoff) {
					return ctx.Err()
				}
				backoff = nextBackoff(backoff)
				continue
			}
			initWait := initTimeout
			if turn.opts.Handoff != nil {
				initWait = handoffInitTimeout
			}
			if _, err := waitResponse(1, initWait); err != nil {
				stream.close()
				return fmt.Errorf("Cloud ACP initialize failed: %w", err)
			}
			if err := stream.write(rpcMsg{
				JSONRPC: "2.0", ID: 2, Method: "session/new",
				Params: map[string]any{"cwd": "/tmp", "mcpServers": anyList(MCPServersPayload(turn.opts.MCPServers))},
			}); err != nil {
				stream.close()
				if !sleepCtx(ctx, backoff) {
					return ctx.Err()
				}
				backoff = nextBackoff(backoff)
				continue
			}
			newResp, err := waitResponse(2, -1)
			if err != nil {
				stream.close()
				return fmt.Errorf("Cloud ACP session/new failed: %w", err)
			}
			if m, ok := newResp.Result.(map[string]any); ok {
				if sid, ok := m["sessionId"].(string); ok && sid != "" {
					cloudAgentSession = sid
				}
			}
			if err := stream.write(rpcMsg{
				JSONRPC: "2.0", ID: promptResultID, Method: "session/prompt",
				Params: map[string]any{
					"sessionId": cloudAgentSession,
					"prompt":    anyList(blocks),
				},
			}); err != nil {
				stream.close()
				if !sleepCtx(ctx, backoff) {
					return ctx.Err()
				}
				backoff = nextBackoff(backoff)
				continue
			}
			promptSent = true
		} else {
			// Rejoin the broadcast: no new prompt, just everything after
			// the last frame this viewer applied.
			if err := stream.write(map[string]any{"type": "acp_resume", "since": lastSeq}); err != nil {
				stream.close()
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if !sleepCtx(ctx, backoff) {
					return ctx.Err()
				}
				backoff = nextBackoff(backoff)
				continue
			}
		}

		live := !resume
		resumeMisses := 0
		finished := false
		for {
			timeout := time.Duration(-1)
			if !live {
				// A resume frame can be lost while the relay re-pairs the
				// new viewer; ask again rather than wait forever.
				timeout = 3 * time.Second
			}
			msg, rerr := stream.next(timeout)
			if rerr != nil {
				slog.Info("Cloud relay stream ended", "error", rerr, "seq", lastSeq, "live", live)
				if !live && errors.Is(rerr, errRunnerNotReady) && resumeMisses < 5 {
					resumeMisses++
					if werr := stream.write(map[string]any{"type": "acp_resume", "since": lastSeq}); werr != nil {
						break
					}
					continue
				}
				break
			}
			live = true
			if !process(&msg) {
				if msg.Epoch != "" && msg.Epoch != epoch {
					stream.close()
					return fmt.Errorf("Cloud runner restarted mid-turn; the turn was lost")
				}
				continue
			}
			switch {
			case msg.Method == "exit" || msg.Type == "exit":
				finished = true
			case msg.Method == "session/update":
				if uerr := turn.apply(msg); uerr != nil {
					slog.Error("Failed to apply cloud update", "error", uerr)
				}
			case msg.Method == "" && fmt.Sprint(msg.ID) == fmt.Sprint(promptResultID):
				if msg.Error != nil {
					stream.close()
					return errors.New(NormalizeAgentText(fmt.Sprintf("Cloud prompt failed: %v", msg.Error)))
				}
				turn.reportUsage(c, ctx, msg.Result)
				finished = true
			}
			if finished {
				break
			}
		}
		if finished {
			stream.close()
			return nil
		}
		if ctx.Err() != nil {
			// A detached turn belongs to the account: closing the local app
			// must not cancel it. Only a non-detached turn stops the agent.
			if !turn.opts.Detached() {
				stream.pauseRemote(cloudAgentSession)
			}
			stream.close()
			return ctx.Err()
		}
		stream.close()
		if !sleepCtx(ctx, backoff) {
			return ctx.Err()
		}
		backoff = nextBackoff(backoff)
	}
}

// CloudWorkReadyNote is the end-of-turn instruction appended after a
// successful cloud turn. It names a command the composer actually
// handles: `/cloud push`. It used to say `/push`, which nothing routed,
// so following the advice typed a prompt instead of publishing anything.
const CloudWorkReadyNote = "\n\n_Cloud work is ready on the cloud machine. Use `/cloud push` to commit and push it, or tell me the branch you want._"

// noteRepoReady tells the user the cloud work is waiting on the orb and
// how to publish it. Nothing is copied back to this machine: the user
// reviews the result, then asks for a branch or pull request.
func (t *cloudTurn) noteRepoReady() {
	if !t.opts.Repo.Known() {
		return
	}
	if err := t.appendText(CloudWorkReadyNote); err != nil {
		slog.Warn("Failed to note cloud work on the transcript", "error", err)
	}
}

// anyList widens typed slices for JSON-RPC params, which carry []any.
func anyList(items []map[string]any) []any {
	out := make([]any, 0, len(items))
	for _, item := range items {
		out = append(out, item)
	}
	return out
}

// noteGap records a hole in the transcript rather than pretending the
// reattached stream was seamless.
func (t *cloudTurn) noteGap(missing int64) {
	if missing <= 0 {
		return
	}
	if err := t.appendText(fmt.Sprintf("\n\n_[cloud stream reconnected; %d earlier frame(s) were not retained]_\n\n", missing)); err != nil {
		slog.Warn("Failed to note cloud stream gap", "error", err)
	}
}

// reportUsage records the turn's token usage on the local session, priced
// from the model config when it has a price and from the gateway when it
// does not.
func (t *cloudTurn) reportUsage(c *Client, ctx context.Context, result any) {
	usage := usageFromResult(result)
	if usage.Empty() {
		return
	}
	pricing := t.opts.Pricing
	if pricing.Empty() {
		if p, ok := c.ModelPricing(ctx, t.opts.ModelBaseURL, t.opts.ModelAPIKey, t.opts.Model); ok {
			pricing = p
		}
	}
	if t.opts.ReportUsage != nil {
		t.opts.ReportUsage(usage, pricing.Cost(usage))
	}
}

// appendText appends a text chunk to the open assistant message and turns any
// Markdown image reference that belongs to a picture the agent already sent
// into a clickable link. The raw text is kept so an image arriving after the
// prose can still link the reference it belongs to.
func (t *cloudTurn) appendText(delta string) error {
	assistant, err := t.current()
	if err != nil {
		return err
	}
	ctx := context.Background()
	if t.images == nil {
		assistant.AppendContent(delta)
		return t.msgs.Update(ctx, *assistant)
	}
	t.rawText += delta
	if t.textPart < 0 || t.textPart >= len(assistant.Parts) {
		assistant.Parts = append(assistant.Parts, message.TextContent{})
		t.textPart = len(assistant.Parts) - 1
	}
	text, _ := t.images.rewrite(t.rawText)
	assistant.Parts[t.textPart] = message.TextContent{Text: text}
	return t.msgs.Update(ctx, *assistant)
}

// applyImage saves one ACP image block and links the reference the agent
// already wrote for it, so the transcript shows a clickable file link even
// when the picture arrives after its prose.
func (t *cloudTurn) applyImage(img *acp.ContentBlockImage) error {
	if t.images == nil {
		return nil
	}
	if _, err := t.images.save(img); err != nil {
		return err
	}
	assistant, err := t.current()
	if err != nil {
		return err
	}
	if t.textPart < 0 || t.textPart >= len(assistant.Parts) {
		return nil
	}
	text, changed := t.images.rewrite(t.rawText)
	if !changed {
		return nil
	}
	assistant.Parts[t.textPart] = message.TextContent{Text: text}
	return t.msgs.Update(context.Background(), *assistant)
}

// toolCallImage returns the first image block a tool call returned, after
// saving it under the session's image directory and marking it shown. It is
// drawn on the tool result in the transcript, so it must not also come back as
// a stray link at the end of the turn (showUnlinkedImages only collects images
// nothing has claimed).
func (t *cloudTurn) toolCallImage(content []acp.ToolCallContent) *acp.ContentBlockImage {
	if t.images == nil || len(content) == 0 {
		return nil
	}
	for _, c := range content {
		if c.Content == nil || c.Content.Content.Image == nil {
			continue
		}
		img := c.Content.Content.Image
		saved, err := t.images.save(img)
		if err != nil {
			slog.Warn("Failed to save cloud tool image", "error", err)
			continue
		}
		t.images.claim([]cloudImage{saved})
		return img
	}
	return nil
}

// showUnlinkedImages appends a link for every image the turn received and the
// agent never referenced, so a picture that travelled over ACP is never
// dropped just because the prose forgot to mention it.
func (t *cloudTurn) showUnlinkedImages() {
	if t.images == nil {
		return
	}
	images := t.images.unclaimed()
	if len(images) == 0 {
		return
	}
	assistant, err := t.current()
	if err != nil {
		slog.Warn("Failed to show unlinked cloud images", "error", err)
		return
	}
	if t.textPart < 0 || t.textPart >= len(assistant.Parts) {
		assistant.Parts = append(assistant.Parts, message.TextContent{})
		t.textPart = len(assistant.Parts) - 1
	}
	current, _ := assistant.Parts[t.textPart].(message.TextContent)
	var sb strings.Builder
	sb.WriteString(current.Text)
	for _, img := range images {
		sb.WriteString("\n\n[" + img.Name + "](" + img.URL + ")")
	}
	assistant.Parts[t.textPart] = message.TextContent{Text: sb.String()}
	t.images.claim(images)
	if err := t.msgs.Update(context.Background(), *assistant); err != nil {
		slog.Warn("Failed to store unlinked cloud images", "error", err)
	}
}

// apply decodes one session/update notification with the real ACP types
// and mirrors the local coordinator's callbacks: text chunks append to
// the open assistant message, tool frames add or finish tool-call parts,
// and a completed tool call records a tool message and starts the next
// assistant message.
func (t *cloudTurn) apply(msg rpcMsg) error {
	paramsData, err := json.Marshal(msg.Params)
	if err != nil {
		return err
	}
	var notification acp.SessionNotification
	if err := json.Unmarshal(paramsData, &notification); err != nil {
		return fmt.Errorf("Failed to decode session update: %w", err)
	}
	update := notification.Update
	ctx := context.Background()

	switch {
	case update.AgentMessageChunk != nil:
		// The canonical ACP image block: the agent sends the picture
		// itself, and its prose refers to it with Markdown image
		// syntax. Keep the bytes locally and link the reference.
		if img := update.AgentMessageChunk.Content.Image; img != nil {
			return t.applyImage(img)
		}
		text := contentBlockText(update.AgentMessageChunk.Content)
		if text == "" {
			return nil
		}
		return t.appendText(text)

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
		// call is folded into a summary group immediately, and a grouped
		// item can no longer receive its tool result.
		call := message.ToolCall{
			ID:   string(tc.ToolCallId),
			Name: toolCallName(tc.Title, tc.Meta),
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

// applyToolCallUpdate folds a tool_calls terminal frame into the
// transcript: the in-flight call is marked finished on the assistant
// message, the tool message records its output, and the assistant
// message is closed so the next text starts a fresh one.
func (t *cloudTurn) applyToolCallUpdate(tu *acp.SessionToolCallUpdate) error {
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
		call = message.ToolCall{ID: callID, Name: toolCallName(strOrEmpty(tu.Title.Ptr()), tu.Meta)}
	}

	if rawInput, ok := tu.RawInput.Value(); ok && rawInput != nil {
		if raw, ok := marshalRaw(rawInput); ok {
			call.Input = raw
		}
	}

	status := tu.Status.Ptr()
	if status == nil || (*status != acp.ToolCallStatusCompleted && *status != acp.ToolCallStatusFailed) {
		// Still running: make sure the call is visible and unfinished.
		assistant, err := t.current()
		if err != nil {
			return err
		}
		assistant.AddToolCall(call)
		return t.msgs.Update(ctx, *assistant)
	}

	call.Finished = true
	content, _ := tu.Content.Value()
	text, _ := toolCallContentText(content)
	// A screenshot travels as an image block beside the text. It is kept on
	// the tool result, which is what the transcript draws as a picture on
	// the user's machine, and on disk under the session's image directory so
	// the reference the agent wrote keeps working later.
	image := t.toolCallImage(content)
	if text == "" {
		text = string(*status)
	}
	isErr := *status == acp.ToolCallStatusFailed

	if call.Name == "" {
		call.Name = toolCallName(strOrEmpty(tu.Title.Ptr()), tu.Meta)
	}
	result := message.ToolResult{ToolCallID: callID, Name: call.Name, Content: text, IsError: isErr}
	if image != nil {
		result.Data = image.Data
		result.MIMEType = image.MimeType
	}
	if _, err := t.msgs.Create(ctx, t.sessionID, message.CreateMessageParams{
		Role:  message.Tool,
		Parts: []message.ContentPart{result},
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
	// Close this step's assistant message so the next text or tool call
	// opens a new one, exactly like a local multi-step run.
	t.finish(message.FinishReasonToolUse, "")
	return nil
}

// toolCallName recovers the Star tool name for a tool frame. The bridge
// puts it in _meta (the ACP extension point) and repeats it as the
// title fallback; unknown tools still render, just without a dedicated
// renderer.
func toolCallName(title string, meta any) string {
	switch m := meta.(type) {
	case map[string]any:
		if name, ok := m["starToolName"].(string); ok && name != "" {
			return name
		}
	case acp.Meta:
		var name string
		if err := m.Get("starToolName", &name); err == nil && name != "" {
			return name
		}
	}
	if title != "" {
		return title
	}
	return "bash"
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
