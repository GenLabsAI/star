package workspace

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"strings"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/envreport"
	"github.com/charmbracelet/crush/internal/handoff"
	"github.com/charmbracelet/crush/internal/memory"
	"github.com/charmbracelet/crush/internal/message"
)

// AgentRunCloud starts one cloud turn for the session and returns once
// it is accepted, mirroring AgentRun's fire-and-forget contract. The
// turn streams into the local message store and ends with a
// RunComplete, so cancellation (AgentCancel), busy probes, and the
// TUI's pending-turn machinery behave exactly like a local run.
func (w *AppWorkspace) AgentRunCloud(ctx context.Context, sessionID, prompt string, attachments ...message.Attachment) error {
	if w.app == nil || w.app.Messages == nil {
		return fmt.Errorf("Cloud mode needs a local workspace")
	}
	model := w.AgentSessionModel(sessionID)
	opts, err := cloud.RunOptionsFromEnv(model.ModelCfg.Model, string(model.ModelCfg.Provider))
	if err != nil {
		return err
	}
	// Decide what the turn works on: the workspace's repository, unless
	// the task names a different GitHub repository. An empty Repo means
	// the turn is not repository-backed.
	opts.Repo = cloud.ResolveRepo(context.Background(), w.WorkingDir(), prompt)
	if opts.Repo.Known() {
		slog.Debug("Cloud turn targets a repository", "repo", opts.Repo.Summary())
	}
	// The cloud agent starts with the same memory index the local prompt
	// gets, so it knows what the account already remembers about this
	// project with no API call. The disk cache is refreshed at app start.
	dataDir := ""
	if cfg := w.Config(); cfg != nil && cfg.Options != nil {
		dataDir = cfg.Options.DataDirectory
	}
	opts.Memory = memory.NewStores(w.WorkingDir(), dataDir).Index(16, 2500)
	// The cloud agent gets the same MCP servers this session has.
	opts.MCPServers = w.cloudMCPServers()
	// A token pasted for this session wins over discovery. It lives only
	// in memory for this process.
	if opts.GitToken == "" {
		opts.GitToken = w.cloudGitToken(sessionID)
	}
	// The selected session model decides what the cloud runner calls:
	// its provider's base URL and API key travel in the session config
	// so picking ML4 (or deca) in the picker just works. DECA_* env
	// stays as the headless fallback when the provider has no usable
	// key of its own.
	if mid, baseURL, apiKey, ok := w.cloudModelCredentials(model); ok {
		opts.Model, opts.ModelBaseURL, opts.ModelAPIKey = mid, baseURL, apiKey
	}
	if opts.NeedsModel() {
		return fmt.Errorf("Cloud mode needs DECA_MODEL, DECA_MODEL_BASE_URL and DECA_MODEL_API_KEY, or a selected model whose provider has a base URL and API key")
	}
	// Orb lifecycle hooks travel with the turn: .agents/setup runs once
	// on a fresh orb, .agents/resume runs on every wake-up. They execute
	// on the ephemeral runner, never locally. Without a project setup
	// script, Star generates the obvious bootstrap (clone plus detected
	// install commands) so a first turn does not start from scratch.
	opts.SetupScript, opts.SetupHash, opts.ResumeScript = cloud.AgentHookScripts(w.WorkingDir())
	if opts.SetupScript == "" {
		opts.SetupScript = cloud.GeneratedSetupScript(opts.Repo, w.cloudStackPlans())
		opts.SetupHash = cloud.SetupHash(opts.SetupScript)
	}
	// A handoff published for this session travels with the turn. The
	// setup step fetches the bundle branch and applies it before the
	// first model step, and the prompt brief stops claiming the tree
	// was left behind.
	handoffPending := false
	if w.app.Handoffs != nil {
		// The durable lease record rebuilds the reference after a restart;
		// the in-memory pending bundle is only an optimization.
		if ref, ok := w.app.Handoffs.CloudRef(ctx, sessionID); ok {
			handoffPending = true
			opts.Handoff = &ref
			opts.SetupScript = cloud.WithHandoff(ref, opts.SetupScript, cloud.RepoDirName(opts.Repo), opts.Repo.Branch)
			opts.SetupHash = cloud.SetupHash(opts.SetupScript)
		}
	}
	// The conversation travels with the one turn that has no cloud history
	// yet. Once a runner owns the session, later turns send only the new
	// request. A thread too large to carry refuses the move instead of
	// dropping turns from the seed.
	if w.app.Messages != nil && sessionID != "" && !cloud.TranscriptSeeded(sessionID) {
		seed, _, err := cloud.TranscriptSeed(ctx, w.app.Messages, sessionID)
		if err != nil {
			return err
		}
		opts.Transcript = seed
	}
	// Price the turn from the selected model when its config carries a
	// price; otherwise the cloud client asks the gateway.
	opts.Pricing = cloud.Pricing{
		Input:       model.CatwalkCfg.Pricing.Input,
		Output:      model.CatwalkCfg.Pricing.Output,
		CacheRead:   model.CatwalkCfg.Pricing.CacheHit,
		CacheCreate: model.CatwalkCfg.Pricing.CacheCreate,
	}
	// A cloud turn records the same usage a local turn does, so the
	// sidebar's context meter and spend move instead of sitting at zero.
	opts.ReportUsage = func(usage cloud.Usage, cost float64) {
		ctx := context.Background()
		sess, err := w.app.Sessions.Get(ctx, sessionID)
		if err != nil {
			slog.Warn("Failed to read session for cloud usage", "error", err)
			return
		}
		// Count the context the way a local turn does (contextTokens in
		// internal/agent/agent.go): cached reads and cache writes occupy
		// the window too.
		sess.PromptTokens = usage.InputTokens + usage.CacheReadTokens + usage.CacheCreateTokens
		sess.CompletionTokens = usage.OutputTokens
		sess.Cost += cost
		if _, err := w.app.Sessions.Save(ctx, sess); err != nil {
			slog.Warn("Failed to record cloud usage", "error", err)
		}
	}
	// Record where this session runs before the turn starts. The row is
	// what the TUI reads after a restart, so a cloud session cannot
	// silently continue locally: /cloud wrote the mode, this writes the
	// fact of a turn actually running there.
	// A pending handoff has already recorded where=cloud,state=moving; the
	// runner naming itself is what moves the record to idle. Writing the
	// empty session here would erase "moving" before anything was applied.
	if w.app.SessionRuntime != nil && !handoffPending {
		if err := w.app.SessionRuntime.SetCloudSession(ctx, sessionID, ""); err != nil {
			slog.Warn("Failed to record cloud session location", "error", err, "session", sessionID)
		}
	}
	// The account owns the thread, and this turn is a run in it. The run's
	// minted deca_run_ token travels to the cloud machine, so it appends to
	// the same transcript without holding a user credential.
	detached := false
	if w.app.Threads != nil {
		threadID, runID, runToken := w.app.Threads.StartCloudRun(context.Background(), sessionID, model.ModelCfg.Model)
		opts.ThreadID = threadID
		opts.RunID = runID
		opts.RunToken = runToken
		if opts.Detached() && runToken != "" {
			// The server records this turn in the account thread; keep this
			// client from appending the same messages a second time.
			w.app.Threads.SuspendRecording(sessionID)
			detached = true
		}
	}
	// Name the cloud session as soon as the runner exists, so the record
	// says which machine the session is attached to. Once the cloud runner
	// owns this session's history, the whole thread is never sent again.
	opts.OnCloudSession = func(cloudSessionID string) {
		// A runner naming itself is proof the holder is alive, so the
		// lease is renewed rather than left to expire mid-session.
		if w.app.Handoffs != nil {
			w.app.Handoffs.RenewLease(context.Background(), sessionID)
		}
		if w.app.SessionRuntime != nil {
			if err := w.app.SessionRuntime.SetCloudSession(context.Background(), sessionID, cloudSessionID); err != nil {
				slog.Warn("Failed to record cloud session id", "error", err, "session", sessionID)
			}
		}
		if err := cloud.MarkTranscriptSeeded(sessionID); err != nil {
			slog.Warn("Failed to mark cloud transcript seeded", "error", err, "session", sessionID)
		}
	}
		}
	}
	client := cloud.NewClient(opts.BaseURL, opts.UserToken, os.Getenv("DECA_AGENT_WORKER_TOKEN"))

	runCtx, cancel := context.WithCancel(context.Background())
	w.trackCloudRun(sessionID, cancel)
	go func() {
		defer w.untrackCloudRun(sessionID, cancel)
		if detached {
			defer w.app.Threads.ResumeRecording(sessionID)
		}
		_ = client.RunCloudSession(runCtx, w.app.Messages, w.app.RunCompletions(), sessionID, prompt, attachments, opts)
	}()
	return nil
}

// CloudTranscriptCheck reports whether the session's whole thread fits in
// one cloud move. It lets the UI refuse /cloud before switching when the
// transcript is too large, saying exactly how large it is instead of
// dropping turns silently.
func (w *AppWorkspace) CloudTranscriptCheck(ctx context.Context, sessionID string) error {
	if w == nil || w.app == nil || w.app.Messages == nil || sessionID == "" {
		return nil
	}
	if cloud.TranscriptSeeded(sessionID) {
		return nil
	}
	_, _, err := cloud.TranscriptSeed(ctx, w.app.Messages, sessionID)
	return err
}

// handbackRunOptions builds the cloud turn that wakes a session so its
// resume hook can snapshot the working tree for the return trip. The model
// does no work: the snapshot happens before the first model step.
func (w *AppWorkspace) handbackRunOptions(ctx context.Context, sessionID string) (cloud.RunOptions, error) {
	model := w.AgentSessionModel(sessionID)
	opts, err := cloud.RunOptionsFromEnv(model.ModelCfg.Model, string(model.ModelCfg.Provider))
	if err != nil {
		return cloud.RunOptions{}, err
	}
	opts.Repo = cloud.ResolveRepo(ctx, w.WorkingDir(), handoff.WakePrompt)
	opts.MCPServers = w.cloudMCPServers()
	if opts.GitToken == "" {
		opts.GitToken = w.cloudGitToken(sessionID)
	}
	if mid, baseURL, apiKey, ok := w.cloudModelCredentials(model); ok {
		opts.Model, opts.ModelBaseURL, opts.ModelAPIKey = mid, baseURL, apiKey
	}
	if opts.NeedsModel() {
		return cloud.RunOptions{}, fmt.Errorf("Handoff needs DECA_MODEL, DECA_MODEL_BASE_URL and DECA_MODEL_API_KEY, or a selected model whose provider has a base URL and API key")
	}
	opts.SetupScript, opts.SetupHash, opts.ResumeScript = cloud.AgentHookScripts(w.WorkingDir())
	if opts.SetupScript == "" {
		opts.SetupScript = cloud.GeneratedSetupScript(opts.Repo, w.cloudStackPlans())
		opts.SetupHash = cloud.SetupHash(opts.SetupScript)
	}
	if ref, ok := w.app.Handoffs.CloudRef(ctx, sessionID); ok {
		opts.Handoff = &ref
		opts.SetupScript = cloud.WithHandoff(ref, opts.SetupScript, cloud.RepoDirName(opts.Repo), opts.Repo.Branch)
		opts.SetupHash = cloud.SetupHash(opts.SetupScript)
		opts.ResumeScript = cloud.WithHandoffResume(ref, opts.ResumeScript, cloud.RepoDirName(opts.Repo))
	}
	opts.OnCloudSession = func(cloudSessionID string) {
		if w.app.Handoffs != nil {
			w.app.Handoffs.RenewLease(context.Background(), sessionID)
		}
		if w.app.SessionRuntime == nil {
			return
		}
		if err := w.app.SessionRuntime.SetCloudSession(context.Background(), sessionID, cloudSessionID); err != nil {
			slog.Warn("Failed to record cloud session id", "error", err, "session", sessionID)
		}
	}
	return opts, nil
}

// cloudModelCredentials resolves the selected session model's inference
// credentials (model id, provider base URL, API key) for the cloud
// runner. Templates like $NVIDIA_API_KEY resolve through the
// workspace resolver; OAuth-only or keyless providers report false so
// the caller falls back to DECA_* env.
func (w *AppWorkspace) cloudModelCredentials(model AgentModel) (modelID, baseURL, apiKey string, ok bool) {
	providerID := string(model.ModelCfg.Provider)
	modelID = model.ModelCfg.Model
	if providerID == "" || modelID == "" {
		return "", "", "", false
	}
	cfg := w.Config()
	if cfg == nil || cfg.Providers == nil {
		return "", "", "", false
	}
	pc, found := cfg.Providers.Get(providerID)
	if !found || pc.Disable {
		return "", "", "", false
	}
	resolver := w.Resolver()
	if resolver == nil {
		return "", "", "", false
	}
	// Unset $VAR templates expand to empty, so a missing credential
	// simply reports false and the caller falls back to DECA_* env.
	key, err := resolver.ResolveValue(pc.APIKey)
	if err != nil || key == "" {
		return "", "", "", false
	}
	base, err := resolver.ResolveValue(pc.BaseURL)
	if err != nil || base == "" {
		return "", "", "", false
	}
	return modelID, base, key, true
}

// AgentIsCloudSessionBusy reports whether a cloud turn is running for
// the session.
func (w *AppWorkspace) AgentIsCloudSessionBusy(sessionID string) bool {
	w.cloudMu.Lock()
	defer w.cloudMu.Unlock()
	_, ok := w.cloudRuns[sessionID]
	return ok
}

// AgentIsCloudBusy reports whether any cloud turn is running.
func (w *AppWorkspace) AgentIsCloudBusy() bool {
	w.cloudMu.Lock()
	defer w.cloudMu.Unlock()
	return len(w.cloudRuns) > 0
}

func (w *AppWorkspace) trackCloudRun(sessionID string, cancel context.CancelFunc) {
	w.cloudMu.Lock()
	defer w.cloudMu.Unlock()
	if w.cloudRuns == nil {
		w.cloudRuns = make(map[string]context.CancelFunc)
	}
	if prev, ok := w.cloudRuns[sessionID]; ok {
		prev()
	}
	w.cloudRuns[sessionID] = cancel
}

func (w *AppWorkspace) untrackCloudRun(sessionID string, cancel context.CancelFunc) {
	w.cloudMu.Lock()
	defer w.cloudMu.Unlock()
	if cur, ok := w.cloudRuns[sessionID]; ok && sameCancel(cur, cancel) {
		delete(w.cloudRuns, sessionID)
	}
}

// CloudGitTokenRequired reports whether a cloud turn would run without
// a GitHub credential for a GitHub-hosted repository, so the TUI can ask
// the user for one before the turn starts. A session that already chose
// to skip the prompt is never asked again.
func (w *AppWorkspace) CloudGitTokenRequired(ctx context.Context, sessionID, prompt string) bool {
	repo := cloud.ResolveRepo(ctx, w.WorkingDir(), prompt)
	if !repo.Known() || repo.Host != "github.com" {
		return false
	}
	w.cloudMu.Lock()
	skipped := w.cloudTokenSkip[sessionID]
	stored := w.cloudTokens[sessionID]
	w.cloudMu.Unlock()
	if skipped || stored != "" {
		return false
	}
	return !cloud.FindGitHubToken(ctx).Available()
}

// SetCloudGitToken remembers a token the user pasted for one cloud
// session. It is kept in memory only.
func (w *AppWorkspace) SetCloudGitToken(sessionID, token string) {
	token = strings.TrimSpace(token)
	if sessionID == "" || token == "" {
		return
	}
	w.cloudMu.Lock()
	defer w.cloudMu.Unlock()
	if w.cloudTokens == nil {
		w.cloudTokens = make(map[string]string)
	}
	w.cloudTokens[sessionID] = token
}

// SkipCloudGitToken records that a session chose to run without a
// GitHub token, so the prompt does not reappear on every turn.
func (w *AppWorkspace) SkipCloudGitToken(sessionID string) {
	if sessionID == "" {
		return
	}
	w.cloudMu.Lock()
	defer w.cloudMu.Unlock()
	if w.cloudTokenSkip == nil {
		w.cloudTokenSkip = make(map[string]bool)
	}
	w.cloudTokenSkip[sessionID] = true
}

func (w *AppWorkspace) cloudGitToken(sessionID string) string {
	w.cloudMu.Lock()
	defer w.cloudMu.Unlock()
	return w.cloudTokens[sessionID]
}

// cloudMCPServers forwards the session's MCP servers to the cloud agent.
// $VAR templates are resolved here, so a token in a header never sits
// unresolved on the cloud machine.
func (w *AppWorkspace) cloudMCPServers() []cloud.MCPServer {
	cfg := w.Config()
	if cfg == nil || cfg.MCP == nil {
		return nil
	}
	servers := make([]cloud.MCPServer, 0, len(cfg.MCP))
	for _, entry := range cfg.MCP.Sorted() {
		m := entry.MCP
		if m.Disabled {
			continue
		}
		kind := string(m.Type)
		if kind == "" {
			kind = "stdio"
		}
		servers = append(servers, cloud.MCPServer{
			Name:    entry.Name,
			Type:    kind,
			Command: m.Command,
			Args:    append([]string(nil), m.Args...),
			Env:     w.resolveCloudValues(m.Env),
			URL:     m.URL,
			Headers: w.resolveCloudValues(m.Headers),
		})
	}
	return servers
}

func (w *AppWorkspace) resolveCloudValues(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	resolver := w.Resolver()
	resolved := make(map[string]string, len(values))
	for name, value := range values {
		if resolver == nil {
			resolved[name] = value
			continue
		}
		out, err := resolver.ResolveValue(value)
		if err != nil {
			slog.Warn("Failed to resolve MCP value for cloud run", "name", name, "error", err)
			continue
		}
		if out == "" {
			continue
		}
		resolved[name] = out
	}
	if len(resolved) == 0 {
		return nil
	}
	return resolved
}

// cloudStackPlans turns detected stacks into the install steps for a
// generated bootstrap script. Build and test commands are deliberately
// left to the task.
func (w *AppWorkspace) cloudStackPlans() []cloud.StackPlan {
	stacks := envreport.DetectStacks(w.WorkingDir())
	plans := make([]cloud.StackPlan, 0, len(stacks))
	for _, stack := range stacks {
		plan := cloud.StackPlan{Name: stack.Name}
		for _, command := range stack.Commands {
			if command.Kind == "install" && command.Command != "" {
				plan.Install = append(plan.Install, command.Command)
			}
		}
		if len(plan.Install) > 0 {
			plans = append(plans, plan)
		}
	}
	return plans
}

// sameCancel compares cancel funcs by identity so a stale deferred
// untrack cannot drop a newer run's entry. Funcs are not comparable
// with ==, so compare their reflect pointers.
func sameCancel(a, b context.CancelFunc) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}
