// Package app wires together services, coordinates agents, and manages
// application lifecycle.
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/catwalk/v3/pkg/catwalk"
	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/agent"
	"github.com/charmbracelet/crush/internal/agent/notify"
	"github.com/charmbracelet/crush/internal/agent/tools/mcp"
	"github.com/charmbracelet/crush/internal/clipboard"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/event"
	"github.com/charmbracelet/crush/internal/filetracker"
	"github.com/charmbracelet/crush/internal/format"
	"github.com/charmbracelet/crush/internal/herdr"
	"github.com/charmbracelet/crush/internal/history"
	"github.com/charmbracelet/crush/internal/hooks"
	"github.com/charmbracelet/crush/internal/log"
	"github.com/charmbracelet/crush/internal/lsp"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/pinentry"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/question"
	"github.com/charmbracelet/crush/internal/runjson"
	"github.com/charmbracelet/crush/internal/search"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/shell"
	"github.com/charmbracelet/crush/internal/skills"
	"github.com/charmbracelet/crush/internal/sshaskpass"
	"github.com/charmbracelet/crush/internal/ui/anim"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/crush/internal/update"
	"github.com/charmbracelet/crush/internal/version"
	"github.com/charmbracelet/crush/internal/worktree"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
)

// UpdateAvailableMsg is sent when a new version has been downloaded and is
// waiting for the next launch.
type UpdateAvailableMsg struct {
	CurrentVersion string
	LatestVersion  string
	IsDevelopment  bool
}

type App struct {
	Sessions    session.Service
	Messages    message.Service
	Search      search.Service
	History     history.Service
	Permissions permission.Service
	Questions   question.Service
	FileTracker filetracker.Service
	Pinentry    *pinentry.Service

	AgentCoordinator agent.Coordinator

	LSPManager *lsp.Manager

	Skills *skills.Manager

	worktreeManager worktree.Manager
	config          *config.ConfigStore

	serviceEventsWG *sync.WaitGroup
	eventsCtx       context.Context
	events          *pubsub.Broker[tea.Msg]
	tuiWG           *sync.WaitGroup

	// global context and cleanup functions
	globalCtx          context.Context
	cleanupFuncs       []func(context.Context) error
	agentNotifications *pubsub.Broker[notify.Notification]
	wakeups            *pubsub.Broker[pubsub.WakeupEvent]
	wakeupsScheduled   *pubsub.Broker[pubsub.WakeupScheduledEvent]
	wakeupsCanceled    *pubsub.Broker[pubsub.WakeupCanceledEvent]
	// runCompletions is the authoritative per-run completion signal,
	// emitted once per top-level agent turn after all message
	// updates have been flushed. Bridged into app.events so SSE
	// subscribers (notably `crush run` in client/server mode) can
	// drive their exit on a deterministic, payload-bearing event
	// instead of guessing from message finish parts.
	runCompletions *pubsub.Broker[notify.RunComplete]

	// herdrClient reports agent state to herdr when running inside
	// a herdr-managed pane. Nil when not in a herdr environment.
	herdrClient *herdr.Client

	// hookRunner runs user hooks for every event; it reads the config
	// store on each event so reloads need no extra wiring.
	hookRunner *hooks.Runner

	// currentSessionID is the session the user is working in, reported
	// by the TUI and the non-interactive runner, for SessionEnd.
	currentSessionID atomic.Value

	// memoryOnce starts post-turn memory extraction exactly once, however
	// many times the coder agent is re-initialized.
	memoryOnce sync.Once
}

// New initializes a new application instance. skillsMgr carries the
// per-workspace skill discovery results computed by the caller; the
// caller is responsible for constructing it (typically via
// skills.NewManager + skills.DiscoverFromConfig).
func New(ctx context.Context, conn *sql.DB, store *config.ConfigStore, skillsMgr *skills.Manager) (*App, error) {
	q := db.New(conn)
	sessions := session.NewService(q, conn)
	messages := message.NewService(q)
	searchSvc := search.NewService(conn, messages)
	files := history.NewService(q, conn)
	cfg := store.Config()
	var mode permission.Mode = permission.ModeNormal
	switch {
	case store.Overrides().PermissionModeName != "":
		mode = store.Overrides().PermissionModeName
	case store.Overrides().PermissionMode == permission.PermissionModeSysadmin:
		mode = permission.ModeSysadmin
	case store.Overrides().SkipPermissionRequests:
		mode = permission.ModeYolo
	}

	skipPermissionsRequests := mode.SkipsPrompts()
	var allowedTools []string
	if cfg.Permissions != nil && cfg.Permissions.AllowedTools != nil {
		allowedTools = cfg.Permissions.AllowedTools
	}

	hookRunner := hooks.NewRunner(func() map[string][]config.HookConfig {
		return store.Config().Hooks
	}, store.WorkingDir(), store.WorkingDir())

	permSvc := permission.NewPermissionService(store.WorkingDir(), skipPermissionsRequests, allowedTools, hookRunner, mode)

	app := &App{
		Sessions:    sessions,
		Messages:    messages,
		Search:      searchSvc,
		History:     files,
		Permissions: permSvc,
		Questions:   question.NewService(),
		FileTracker: filetracker.NewService(q, store.WorkingDir()),
		Pinentry:    pinentry.DefaultService(),
		LSPManager:  lsp.NewManager(store),
		Skills:      skillsMgr,

		globalCtx:  ctx,
		hookRunner: hookRunner,

		config: store,

		events:             pubsub.NewCoalescingBroker(eventCoalesceKey),
		serviceEventsWG:    &sync.WaitGroup{},
		tuiWG:              &sync.WaitGroup{},
		agentNotifications: pubsub.NewBroker[notify.Notification](),
		wakeups:            pubsub.NewBroker[pubsub.WakeupEvent](),
		wakeupsScheduled:   pubsub.NewBroker[pubsub.WakeupScheduledEvent](),
		wakeupsCanceled:    pubsub.NewBroker[pubsub.WakeupCanceledEvent](),
		runCompletions:     pubsub.NewBroker[notify.RunComplete](),
	}

	app.setupEvents()
	app.setupSearchIndexer(ctx)

	// Start the pinentry watcher so terminal-based GPG passphrase prompts
	// (pinentry-curses/pinentry-tty) get exclusive terminal access while a
	// shell command runs. It only polls while commands are executing, and
	// stops with the events pipeline.
	app.Pinentry.Start(app.eventsCtx)

	// Enable the integrated pinentry: GPG passphrase/PIN prompts are
	// rendered as native dialogs (loopback pinentry) for Crush-spawned
	// processes without touching GPG or git configuration. The
	// terminal-handover watcher above remains the fallback.
	if cfg.Options.GetPinentryIntegrated() {
		if executable, err := os.Executable(); err != nil {
			slog.Warn("Integrated pinentry unavailable", "error", err)
		} else if cleanup, err := pinentry.StartIntegration(ctx, executable, cfg.Options.GetPinentryCacheTimeout()); err != nil {
			slog.Warn("Integrated pinentry unavailable", "error", err)
		} else {
			app.cleanupFuncs = append(app.cleanupFuncs, func(context.Context) error {
				cleanup()
				return nil
			})
		}
	}

	// Enable the integrated ssh askpass: OpenSSH credential and
	// confirmation prompts (passwords, key passphrases, security key
	// touches) for Crush-spawned commands are rendered as native
	// dialogs. The redirect is environment-scoped; no ssh configuration
	// or files are modified.
	if executable, err := os.Executable(); err != nil {
		slog.Warn("Integrated ssh prompts unavailable", "error", err)
	} else if cleanup, err := sshaskpass.StartIntegration(ctx, executable); err != nil {
		slog.Warn("Integrated ssh prompts unavailable", "error", err)
	} else {
		app.cleanupFuncs = append(app.cleanupFuncs, func(context.Context) error {
			cleanup()
			return nil
		})
	}

	// Initialize clipboard support. This is best-effort; if it fails
	// (e.g., headless environment), clipboard operations will return nil.
	if err := clipboard.Init(); err != nil {
		slog.Warn("Clipboard initialization failed", "error", err)
	}

	// Arm initialization synchronously before launching it so WaitForInit
	// blocks for the in-flight init instead of racing the goroutine and
	// returning before any MCP tools register.
	mcp.ArmInit()
	// Config-disabled servers the user enabled via Toggle MCPs have a
	// repository-scoped enabled override; force-start them so the toggle
	// survives restarts. A read failure only means the override is skipped.
	var forceStart []string
	if enabled, err := app.Sessions.MCPServersEnabled(ctx); err != nil {
		slog.Warn("Failed to list enabled MCP overrides; config-disabled servers stay disabled", "error", err)
	} else {
		for _, name := range enabled {
			if m, ok := store.Config().MCP[name]; ok && m.Disabled {
				forceStart = append(forceStart, name)
			}
		}
	}
	// Servers disabled for this repository via Toggle MCPs are not started.
	localDisabled, err := app.Sessions.MCPDisabledServers(ctx)
	if err != nil {
		slog.Warn("Failed to list disabled MCP overrides; starting them anyway", "error", err)
	}
	// MCP clients are process-global and a server hosts one app per
	// workspace, so hold a reference that keeps another app's shutdown from
	// closing them. The mcp.Close cleanup below releases it.
	mcp.Acquire()
	go mcp.Initialize(ctx, app.Permissions, store, forceStart, localDisabled)

	// Start herdr integration when running inside a herdr pane.
	app.herdrClient = herdr.Init()
	herdr.BridgeLocal(ctx, app.herdrClient, herdr.BridgeSources{
		PermRequests:      app.Permissions,
		PermNotifications: app.Permissions,
		RunCompletions:    app.runCompletions,
		Messages:          app.Messages,
	})

	// Release the shared database connection on shutdown. The pool
	// closes the underlying *sql.DB when the last reference is released.
	dataDir := cfg.Options.DataDirectory
	app.worktreeManager = worktree.NewManager(store.WorkingDir(), filepath.Join(dataDir, "worktrees"))
	app.cleanupFuncs = append(
		app.cleanupFuncs,
		func(context.Context) error { return db.Release(dataDir) },
		func(ctx context.Context) error { return mcp.Close(ctx) },
		app.worktreeManager.Cleanup,
	)

	// TODO: remove the concept of agent config, most likely.
	if !cfg.IsConfigured() {
		slog.Warn("No agent configuration found")
		return app, nil
	}
	if err := app.InitCoderAgent(ctx); err != nil {
		// A failed app is never shut down, so release its MCP reference.
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = mcp.Close(closeCtx)
		cancel()
		return nil, fmt.Errorf("failed to initialize coder agent: %w", err)
	}
	go app.refreshDiscoveredModels(ctx, app.AgentCoordinator)

	// Set up callback for LSP state updates.
	app.LSPManager.SetCallback(func(name string, client *lsp.Client) {
		if client == nil {
			updateLSPState(name, lsp.StateUnstarted, nil, nil, 0)
			return
		}
		client.SetDiagnosticsCallback(updateLSPDiagnostics)
		updateLSPState(name, client.GetServerState(), nil, client, 0)
	})

	// TrackConfigured must run after SetCallback so the callback is already
	// installed when configured-but-not-yet-started LSPs are announced.
	go app.LSPManager.TrackConfigured(ctx)

	return app, nil
}

// refreshDiscoveredModels updates custom provider models that startup took
// from the discovery cache. The coordinator is passed in rather than read
// from app so this goroutine never races a later InitCoderAgent.
func (app *App) refreshDiscoveredModels(ctx context.Context, coordinator agent.Coordinator) {
	defer log.RecoverPanic("app.refreshDiscoveredModels", nil)
	reloaded, err := app.config.RefreshDiscoveredModels(ctx)
	if err != nil {
		slog.Warn("Failed to apply refreshed provider models", "error", err)
	}
	if !reloaded {
		return
	}
	if err := coordinator.UpdateModels(ctx); err != nil {
		slog.Warn("Failed to update agent models after discovery", "error", err)
	}
}

// Config returns the pure-data configuration.
func (app *App) Config() *config.Config {
	return app.config.Config()
}

// Store returns the config store.
func (app *App) Store() *config.ConfigStore {
	return app.config
}

// Events returns a per-caller subscription channel for application events.
// Each caller receives its own channel; all callers receive every event.
func (app *App) Events(ctx context.Context) <-chan pubsub.Event[tea.Msg] {
	return app.events.Subscribe(ctx)
}

// EventsWithOverflow is like [App.Events], but also returns a channel that
// is closed the first time an event is dropped for this caller because it
// fell behind. See [pubsub.Broker.SubscribeWithOverflow].
func (app *App) EventsWithOverflow(ctx context.Context) (<-chan pubsub.Event[tea.Msg], <-chan struct{}) {
	return app.events.SubscribeWithOverflow(ctx)
}

// SendEvent publishes a message to all event subscribers.
func (app *App) SendEvent(msg tea.Msg) {
	app.events.Publish(pubsub.UpdatedEvent, msg)
}

// AgentNotifications returns the broker for agent notification events.
func (app *App) AgentNotifications() *pubsub.Broker[notify.Notification] {
	return app.agentNotifications
}

// RunCompletions returns the broker for the authoritative per-run
// terminal RunComplete events. The dispatcher (backend.runAgent) uses
// it to emit a reliable terminal event when a run fails before the
// coordinator could publish one of its own.
func (app *App) RunCompletions() *pubsub.Broker[notify.RunComplete] {
	return app.runCompletions
}

// ReportCurrentSession tells herdr which session the user is now
// viewing so it can persist a resumable reference for the pane. Safe
// to call when not running inside a herdr pane; the underlying client
// is nil-safe. Call this whenever the active session changes (load,
// new, or select).
func (app *App) ReportCurrentSession(sessionID string) {
	app.currentSessionID.Store(sessionID)
	app.herdrClient.SetSessionID(sessionID)
}

// RunNonInteractive runs the application in non-interactive mode with the
// given prompt. w owns the output: plain text, one JSON object or a
// JSON event stream. A nil w keeps the plain-text behaviour.
func (app *App) RunNonInteractive(ctx context.Context, output io.Writer, prompt, largeModel, smallModel, reasoningEffort string, hideSpinner bool, continueSessionID string, useLast bool, w *runjson.Writer) error {
	slog.Info("Running in non-interactive mode")

	if w == nil {
		w = runjson.New(output, runjson.Options{})
	}

	// No dialog can answer an integrated pinentry prompt here, so GPG
	// would wait forever: let the agent's own pinentry ask instead.
	pinentry.DisableIntegration()

	// No dialog can answer an ssh prompt here, so ssh would wait forever:
	// let it fail instead.
	sshaskpass.DisableIntegration()

	// Re-initialize the coder agent without interactive-only tools.
	if err := app.InitCoderAgentNonInteractive(ctx); err != nil {
		return fmt.Errorf("failed to reinitialize agent for non-interactive mode: %w", err)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	if largeModel != "" || smallModel != "" {
		if err := app.overrideModelsForNonInteractive(ctx, largeModel, smallModel); err != nil {
			return fmt.Errorf("failed to override models: %w", err)
		}
	}

	// The reasoning effort applies to the model that will actually run.
	// On a continued session without an explicit model override, the
	// model is resolved later from the session's last assistant message,
	// so the override is applied after that restore instead.
	deferredEffort := (continueSessionID != "" || useLast) && largeModel == "" && smallModel == ""
	if reasoningEffort != "" && !deferredEffort {
		if err := app.overrideReasoningEffort(ctx, reasoningEffort); err != nil {
			return err
		}
	}

	var (
		spinner   *format.Spinner
		stderrTTY bool
		progress  bool
	)

	stderrTTY = term.IsTerminal(os.Stderr.Fd())
	progress = app.config.Config().Options.Progress == nil || *app.config.Config().Options.Progress

	if !hideSpinner && stderrTTY {
		activeTheme := ""
		if cfg := app.config.Config(); cfg != nil && cfg.Options != nil && cfg.Options.TUI != nil {
			activeTheme = cfg.Options.TUI.ActiveTheme
		}
		t := styles.ThemeFromConfig(activeTheme)

		spinner = format.NewSpinner(ctx, cancel, anim.Settings{
			Size:        10,
			Label:       "Generating",
			GradColorA:  t.WorkingGradFromColor,
			GradColorB:  t.WorkingGradToColor,
			CycleColors: true,
		})
		spinner.Start()
	}

	// Helper function to stop spinner once.
	stopSpinner := func() {
		if !hideSpinner && spinner != nil {
			spinner.Stop()
			spinner = nil
		}
	}

	// Non-interactive runs get a single shot at the tool palette, so wait for
	// MCP initialization to settle before reading MCP tools. The coordinator
	// waits again for the same reason (it is the gate the client/server path
	// goes through); doing it here too surfaces the failure before we create a
	// session, and lets the UpdateModels below see every MCP tool. The wait is
	// bounded so a server wedged mid-handshake cannot stall the one-shot run
	// for its full connect timeout; past the budget the run proceeds without
	// the unfinished servers' tools.
	if err := mcp.WaitForInitBudget(ctx, mcp.InitWaitBudget); err != nil {
		return fmt.Errorf("failed to wait for MCP initialization: %w", err)
	}

	// force update of agent models before running so mcp tools are loaded
	app.AgentCoordinator.UpdateModels(ctx)

	defer stopSpinner()

	sess, err := app.resolveSession(ctx, continueSessionID, useLast)
	if err != nil {
		return fmt.Errorf("failed to create session for non-interactive mode: %w", err)
	}

	if continueSessionID != "" || useLast {
		slog.Info("Continuing session for non-interactive run", "session_id", sess.ID)
		// If no explicit model override was requested, restore the
		// model/provider from the last assistant message in the
		// session, provided it is still available.
		if largeModel == "" && smallModel == "" {
			if err := app.restoreModelFromSession(ctx, sess.ID); err != nil {
				slog.Warn("Failed to restore model from session", "error", err)
			}
		}
	} else {
		slog.Info("Created session for non-interactive run", "session_id", sess.ID)
	}

	if reasoningEffort != "" && deferredEffort {
		if err := app.overrideReasoningEffort(ctx, reasoningEffort); err != nil {
			return err
		}
	}

	// Automatically approve all permission requests for this non-interactive
	// session.
	app.Permissions.AutoApproveSession(sess.ID)

	// Report session identity to herdr.
	app.ReportCurrentSession(sess.ID)

	// Report the session ID, the spend before this run and the live spend
	// of the session, so the caps and the JSON output are accurate.
	w.Start(sess.ID)
	w.SetCostBaseline(sess.Cost)
	sessionEvents := app.Sessions.Subscribe(ctx)

	// Message IDs that already exist, so a continued session's history is
	// not counted as this run's turns or tool results.
	knownMessages := make(map[string]struct{})
	if existing, err := app.Messages.List(ctx, sess.ID); err != nil {
		slog.Warn("Non-interactive: failed to list existing messages", "session_id", sess.ID, "error", err)
	} else {
		for _, m := range existing {
			knownMessages[m.ID] = struct{}{}
		}
	}

	// Subscribe before the run starts so no message update is missed. The
	// broker drops events for a subscriber that does not exist yet.
	messageEvents := app.Messages.Subscribe(ctx)
	messageReadBytes := make(map[string]int)
	var printed bool

	type response struct {
		result *fantasy.AgentResult
		err    error
	}
	done := make(chan response, 1)

	go func(ctx context.Context, sessionID, prompt string) {
		result, err := app.AgentCoordinator.Run(ctx, sess.ID, prompt)
		if err != nil {
			done <- response{
				err: fmt.Errorf("failed to start agent processing stream: %w", err),
			}
			return
		}
		done <- response{
			result: result,
		}
	}(ctx, sess.ID, prompt)

	defer func() {
		if progress && stderrTTY {
			_, _ = fmt.Fprintf(os.Stderr, ansi.ResetProgressBar)
		}

		// Always print a newline at the end. If output is a TTY this will
		// prevent the prompt from overwriting the last line of output. In
		// JSON mode the document must stay parseable, so it is skipped.
		if !w.JSON() {
			_, _ = fmt.Fprintln(output)
		}
	}()

	for {
		if progress && stderrTTY {
			// HACK: Reinitialize the terminal progress bar on every iteration
			// so it doesn't get hidden by the terminal due to inactivity.
			_, _ = fmt.Fprintf(os.Stderr, ansi.SetIndeterminateProgressBar)
		}

		select {
		case result := <-done:
			stopSpinner()
			reconcileFinalMessages(ctx, app, w, sess.ID, knownMessages, messageReadBytes, &printed)
			if result.result != nil {
				// The agent reports every step it ran, which is the exact
				// turn count even when no message event was seen.
				w.SetTurns(len(result.result.Steps))
			}
			if result.err != nil {
				if errors.Is(result.err, context.Canceled) || errors.Is(result.err, agent.ErrRequestCancelled) {
					slog.Debug("Non-interactive: agent processing cancelled", "session_id", sess.ID)
					// A cap stops the run through the context, so report it
					// as a cap; a real interrupt stays an error.
					if w.Limit() == nil && ctx.Err() != nil {
						return finishRun(w, ctx.Err())
					}
					return finishRun(w, nil)
				}
				return finishRun(w, fmt.Errorf("agent processing failed: %w", result.err))
			}
			return finishRun(w, nil)

		case event := <-sessionEvents:
			if event.Payload.ID == sess.ID {
				w.SetCostUSD(event.Payload.Cost)
			}

		case event := <-messageEvents:
			msg := event.Payload
			if msg.SessionID == sess.ID && msg.Role == message.Tool {
				observeToolResults(w, msg)
			}
			if msg.SessionID == sess.ID && msg.Role == message.Assistant && len(msg.Parts) > 0 {
				stopSpinner()
				if !msg.IsSummaryMessage {
					w.Turn(msg.ID, msg.FinishReason() == message.FinishReasonToolUse)
				}

				content := msg.Content().String()
				readBytes := messageReadBytes[msg.ID]

				if len(content) < readBytes {
					slog.Error("Non-interactive: message content is shorter than read bytes", "message_length", len(content), "read_bytes", readBytes)
					return fmt.Errorf("message content is shorter than read bytes: %d < %d", len(content), readBytes)
				}

				part := content[readBytes:]
				// Trim leading whitespace. Sometimes the LLM includes leading
				// formatting and indentation, which we don't want here.
				if readBytes == 0 {
					part = strings.TrimLeft(part, " \t")
				}
				// Ignore initial whitespace-only messages.
				if printed || strings.TrimSpace(part) != "" {
					printed = true
					w.Text(part)
				}
				messageReadBytes[msg.ID] = len(content)
			}

		case <-ctx.Done():
			stopSpinner()
			reconcileFinalMessages(ctx, app, w, sess.ID, knownMessages, messageReadBytes, &printed)
			return finishRun(w, ctx.Err())
		}

		// A cap stops the run at the next boundary, after the event that
		// crossed it has been written.
		if w.Limit() != nil {
			cancel()
		}
	}
}

// finishRun writes the final output of the run and maps it to an exit
// error.
func finishRun(w *runjson.Writer, runErr error) error {
	_, err := w.Finish(runErr)
	return err
}

// reconcileFinalMessages reads the session after the run and fills in what
// the event stream did not deliver: turns, tool results (so a refusal or a
// tool failure is never missed) and the tail of the final answer. The run
// can finish before its last message update reaches the loop, and the JSON
// outcome must not depend on that race.
func reconcileFinalMessages(ctx context.Context, app *App, w *runjson.Writer, sessionID string, known map[string]struct{}, read map[string]int, printed *bool) {
	msgs, err := app.Messages.List(context.WithoutCancel(ctx), sessionID)
	if err != nil {
		slog.Warn("Non-interactive: failed to read the final messages", "session_id", sessionID, "error", err)
		return
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		if _, ok := known[msg.ID]; ok || msg.IsSummaryMessage {
			continue
		}
		switch msg.Role {
		case message.Assistant:
			if len(msg.Parts) > 0 {
				w.CountTurn(msg.ID)
			}
		case message.Tool:
			observeToolResults(w, msg)
		}
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		msg := msgs[i]
		if msg.Role != message.Assistant || msg.IsSummaryMessage {
			continue
		}
		content := msg.Content().String()
		readBytes := read[msg.ID]
		if len(content) <= readBytes {
			return
		}
		tail := content[readBytes:]
		if readBytes == 0 {
			tail = strings.TrimLeft(tail, " \t")
		}
		if *printed || strings.TrimSpace(tail) != "" {
			*printed = true
			w.Text(tail)
		}
		return
	}
}

// observeToolResults records the tool results of one tool message, so the
// writer can report refusals and tool failures.
func observeToolResults(w *runjson.Writer, msg message.Message) {
	for _, tr := range msg.ToolResults() {
		refused := tr.IsError && runjson.IsRefusal(tr.Content)
		w.ToolResult(msg.ID, tr.ToolCallID, tr.Name, tr.IsError, refused)
	}
}

func (app *App) UpdateAgentModel(ctx context.Context) error {
	if app.AgentCoordinator == nil {
		return fmt.Errorf("agent configuration is missing")
	}
	return app.AgentCoordinator.UpdateModels(ctx)
}

// restoreModelFromSession reads the last assistant message in the
// session and, if it used a different provider/model than the current
// config, overrides the preferred model in-memory (non-persistent)
// provided the provider/model is still available. This ensures that
// continuing a session uses the same model that produced the last
// response.
func (app *App) restoreModelFromSession(ctx context.Context, sessionID string) error {
	lastMsg, err := app.Messages.GetLastAssistantMessage(ctx, sessionID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("failed to get last assistant message: %w", err)
	}
	if lastMsg.Provider == "" || lastMsg.Model == "" {
		return nil
	}

	cfg := app.config.Config()
	currentLarge := cfg.Models[config.SelectedModelTypeLarge]
	if currentLarge.Provider == lastMsg.Provider && currentLarge.Model == lastMsg.Model {
		return nil
	}

	if !cfg.IsModelAvailable(lastMsg.Provider, lastMsg.Model) {
		slog.Debug("Skipping model restoration: provider/model not available",
			"provider", lastMsg.Provider,
			"model", lastMsg.Model)
		return nil
	}

	app.config.OverridePreferredModel(config.SelectedModelTypeLarge, config.SelectedModel{
		Provider: lastMsg.Provider,
		Model:    lastMsg.Model,
	})
	if _, ok := cfg.Models[config.SelectedModelTypeSmall]; !ok {
		smallModel := app.GetDefaultSmallModel(lastMsg.Provider)
		app.config.OverridePreferredModel(config.SelectedModelTypeSmall, smallModel)
	}
	if err := app.AgentCoordinator.UpdateModels(ctx); err != nil {
		return fmt.Errorf("failed to update agent models: %w", err)
	}
	slog.Info("Restored model from session",
		"provider", lastMsg.Provider,
		"model", lastMsg.Model)
	return nil
}

// overrideModelsForNonInteractive parses the model strings and temporarily
// overrides the model configurations, then rebuilds the agent.
// Format: "model-name" (searches all providers) or "provider/model-name".
// Model matching is case-insensitive.
// If largeModel is provided but smallModel is not, the small model defaults to
// the provider's default small model.
func (app *App) overrideModelsForNonInteractive(ctx context.Context, largeModel, smallModel string) error {
	providers := app.config.Config().Providers.Copy()

	largeMatches, smallMatches, err := findModels(providers, largeModel, smallModel)
	if err != nil {
		return err
	}

	var largeProviderID string

	// Override large model.
	if largeModel != "" {
		found, err := validateMatches(largeMatches, largeModel, "large")
		if err != nil {
			return err
		}
		largeProviderID = found.provider
		slog.Info("Overriding large model for non-interactive run", "provider", found.provider, "model", found.modelID)
		app.config.OverridePreferredModel(config.SelectedModelTypeLarge, config.SelectedModel{
			Provider: found.provider,
			Model:    found.modelID,
		})
	}

	// Override small model.
	switch {
	case smallModel != "":
		found, err := validateMatches(smallMatches, smallModel, "small")
		if err != nil {
			return err
		}
		slog.Info("Overriding small model for non-interactive run", "provider", found.provider, "model", found.modelID)
		app.config.OverridePreferredModel(config.SelectedModelTypeSmall, config.SelectedModel{
			Provider: found.provider,
			Model:    found.modelID,
		})

	case largeModel != "":
		// No small model specified, but large model was - use provider's default.
		smallCfg := app.GetDefaultSmallModel(largeProviderID)
		app.config.OverridePreferredModel(config.SelectedModelTypeSmall, smallCfg)
	}

	return app.AgentCoordinator.UpdateModels(ctx)
}

// overrideReasoningEffort validates the requested reasoning effort against
// the large model in effect for this run (which may have been overridden by
// --model or restored from a continued session) and applies it as an
// in-memory override.
func (app *App) overrideReasoningEffort(ctx context.Context, reasoningEffort string) error {
	cfg := app.config.Config()
	selected, ok := cfg.Models[config.SelectedModelTypeLarge]
	if !ok {
		return fmt.Errorf("no large model selected; set one with the --model flag or 'model large'")
	}
	if err := cfg.ValidateReasoningEffort(selected.Provider, selected.Model, reasoningEffort); err != nil {
		return err
	}
	selected.ReasoningEffort = reasoningEffort
	slog.Info("Overriding reasoning effort for non-interactive run",
		"provider", selected.Provider,
		"model", selected.Model,
		"reasoning_effort", reasoningEffort)
	app.config.OverridePreferredModel(config.SelectedModelTypeLarge, selected)
	return app.AgentCoordinator.UpdateModels(ctx)
}

// GetDefaultSmallModel returns the default small model for the given
// provider. Falls back to the large model if no default is found.
func (app *App) GetDefaultSmallModel(providerID string) config.SelectedModel {
	cfg := app.config.Config()
	largeModelCfg := cfg.Models[config.SelectedModelTypeLarge]

	// Find the provider in the known providers list to get its default small model.
	knownProviders, _ := config.Providers(cfg)
	var knownProvider *catwalk.Provider
	for _, p := range knownProviders {
		if string(p.ID) == providerID {
			knownProvider = &p
			break
		}
	}

	// For unknown/local providers, use the large model as small.
	if knownProvider == nil {
		slog.Warn("Using large model as small model for unknown provider", "provider", providerID, "model", largeModelCfg.Model)
		return largeModelCfg
	}

	defaultSmallModelID := knownProvider.DefaultSmallModelID
	model := cfg.GetModel(providerID, defaultSmallModelID)
	if model == nil {
		slog.Warn("Default small model not found, using large model", "provider", providerID, "model", largeModelCfg.Model)
		return largeModelCfg
	}

	// A subscription-authenticated provider only serves the models its
	// subscription grants, so the default small model must come from that
	// catalog as well. This applies to ChatGPT-authenticated OpenAI and
	// Grok-authenticated xAI alike.
	if largeModelCfg.Provider == providerID {
		var pick func(config.ProviderConfig) *catwalk.Model
		switch providerID {
		case string(catwalk.InferenceProviderOpenAI):
			pick = chatGPTSmallModel
		case string(catwalk.InferenceProviderXAI):
			pick = grokSmallModel
		}
		if pick != nil {
			if pc, ok := cfg.Providers.Get(providerID); ok && pc.OAuthToken != nil {
				if small := pick(pc); small != nil {
					return config.SelectedModel{
						Provider:        providerID,
						Model:           small.ID,
						MaxTokens:       small.DefaultMaxTokens,
						ReasoningEffort: small.Reasoning.DefaultEffortLevel,
					}
				}
				return largeModelCfg
			}
		}
	}

	slog.Info("Using provider default small model", "provider", providerID, "model", defaultSmallModelID)
	return config.SelectedModel{
		Provider:        providerID,
		Model:           defaultSmallModelID,
		MaxTokens:       model.DefaultMaxTokens,
		ReasoningEffort: model.Reasoning.DefaultEffortLevel,
	}
}

// chatGPTSmallModel picks a lightweight model from the ChatGPT catalog,
// preferring a "mini" variant and falling back to the last entry (the
// catalog lists heavier models first). Returns nil when the catalog is
// empty.
func chatGPTSmallModel(pc config.ProviderConfig) *catwalk.Model {
	for i := range pc.ChatGPTModels {
		if strings.Contains(pc.ChatGPTModels[i].ID, "mini") {
			return &pc.ChatGPTModels[i]
		}
	}
	if len(pc.ChatGPTModels) > 0 {
		return &pc.ChatGPTModels[len(pc.ChatGPTModels)-1]
	}
	return nil
}

// grokSmallModel picks a lightweight model from the Grok catalog,
// preferring a "fast" or "mini" variant and falling back to the last
// entry (the catalog lists heavier models first). Returns nil when the
// catalog is empty.
func grokSmallModel(pc config.ProviderConfig) *catwalk.Model {
	for _, marker := range []string{"fast", "mini"} {
		for i := range pc.GrokModels {
			if strings.Contains(pc.GrokModels[i].ID, marker) {
				return &pc.GrokModels[i]
			}
		}
	}
	if len(pc.GrokModels) > 0 {
		return &pc.GrokModels[len(pc.GrokModels)-1]
	}
	return nil
}

// setupSubscriber fans a service's event stream into the shared events broker
// on serviceEventsWG, re-publishing each upstream event as a tea.Msg.
func setupSubscriber[T any](
	ctx context.Context,
	wg *sync.WaitGroup,
	name string,
	subscriber func(context.Context) <-chan pubsub.Event[T],
	events *pubsub.Broker[tea.Msg],
) {
	wg.Go(func() {
		subCh := subscriber(ctx)
		for {
			select {
			case event, ok := <-subCh:
				if !ok {
					slog.Debug("Subscription channel closed", "name", name)
					return
				}
				events.Publish(pubsub.UpdatedEvent, tea.Msg(event))
			case <-ctx.Done():
				slog.Debug("Subscription cancelled", "name", name)
				return
			}
		}
	})
}

// setupSubscriberMustDeliver is the bounded-blocking fan-in variant of
// setupSubscriber: it re-publishes upstream events using PublishMustDeliver.
func setupSubscriberMustDeliver[T any](
	ctx context.Context,
	wg *sync.WaitGroup,
	name string,
	subscriber func(context.Context) <-chan pubsub.Event[T],
	events *pubsub.Broker[tea.Msg],
) {
	wg.Go(func() {
		subCh := subscriber(ctx)
		for {
			select {
			case event, ok := <-subCh:
				if !ok {
					slog.Debug("Subscription channel closed", "name", name)
					return
				}
				events.PublishMustDeliver(ctx, pubsub.UpdatedEvent, tea.Msg(event))
			case <-ctx.Done():
				slog.Debug("Subscription cancelled", "name", name)
				return
			}
		}
	})
}

func (app *App) setupEvents() {
	ctx, cancel := context.WithCancel(app.globalCtx)
	app.eventsCtx = ctx
	app.subscribe(ctx, "sessions", app.Sessions.Subscribe)
	app.subscribe(ctx, "messages", app.Messages.Subscribe)
	app.subscribeMustDeliver(ctx, "permissions", app.Permissions.Subscribe)
	app.subscribeMustDeliver(ctx, "permissions-notifications", app.Permissions.SubscribeNotifications)
	app.subscribeMustDeliver(ctx, "question-batches", app.Questions.Subscribe)
	app.subscribeMustDeliver(ctx, "question-notifications", app.Questions.SubscribeNotifications)
	// SSH credential prompts hang a running ssh command if lost, so
	// the fan-in must not drop them.
	app.subscribeMustDeliver(ctx, "ssh-prompts", sshaskpass.DefaultPrompts().Subscribe)
	app.subscribeMustDeliver(ctx, "ssh-notifications", sshaskpass.DefaultPrompts().SubscribeNotifications)
	app.subscribeMustDeliver(ctx, "permissions-mode", app.Permissions.SubscribeModeChanges)
	app.subscribe(ctx, "history", app.History.Subscribe)
	app.subscribe(ctx, "agent-notifications", app.agentNotifications.Subscribe)
	app.subscribe(ctx, "wakeups", app.wakeups.Subscribe)
	app.subscribe(ctx, "wakeups-scheduled", app.wakeupsScheduled.Subscribe)
	app.subscribe(ctx, "wakeups-canceled", app.wakeupsCanceled.Subscribe)
	// Pinentry transitions are rare and drive the terminal handover, so
	// they must not be dropped: a lost release/restore would leave the
	// terminal in the wrong state. The same goes for integrated pinentry
	// credential prompts, which hang a GPG command if lost.
	app.subscribeMustDeliver(ctx, "pinentry", app.Pinentry.Subscribe)
	app.subscribeMustDeliver(ctx, "pinentry-prompts", pinentry.DefaultPrompts().Subscribe)
	app.subscribeMustDeliver(ctx, "pinentry-notifications", pinentry.DefaultPrompts().SubscribeNotifications)
	app.subscribeMustDeliver(ctx, "run-completions", app.runCompletions.Subscribe)
	app.subscribe(ctx, "mcp", mcp.SubscribeEvents)
	app.subscribe(ctx, "mcp-channels", app.subscribeScopedChannelEvents)
	app.subscribe(ctx, "lsp", SubscribeLSPEvents)
	// Keep looking for a new release so the TUI can offer the update for as
	// long as one is outstanding, not just for the first seconds of a run.
	app.serviceEventsWG.Go(func() { app.pollForUpdates(ctx) })
	if app.Skills != nil {
		setupSubscriber(ctx, app.serviceEventsWG, "skills", app.Skills.SubscribeEvents, app.events)
	}
	cleanupFunc := func(ctx context.Context) error {
		cancel()
		// Bounded wait: a subscriber that never observes cancel
		// must not hang headless commands (e.g. `star run`) in
		// Shutdown forever. Shutdown callers already bound ctx.
		done := make(chan struct{})
		go func() {
			app.serviceEventsWG.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-ctx.Done():
			slog.Warn("Timed out waiting for service events to shut down")
		}
		app.events.Shutdown()
		return nil
	}
	app.cleanupFuncs = append(app.cleanupFuncs, cleanupFunc)
}

// subscribeScopedChannelEvents forwards channel message events for servers
// this workspace both declares in its MCP config and opted in (via
// --channels or channel_enabled; see mcp.ChannelOptIn).
// The MCP broker is process-global and channel events carry no workspace
// identity, so this per-app scoping is what keeps another workspace's channel
// messages out of this app's event stream (see mcp.SubscribeChannelEvents).
// The scoped events feed the TUI's in-process injection and, in server mode,
// the SSE stream to attached clients.
func (app *App) subscribeScopedChannelEvents(ctx context.Context) <-chan pubsub.Event[mcp.Event] {
	raw := mcp.SubscribeChannelEvents(ctx)
	scoped := make(chan pubsub.Event[mcp.Event], 64)
	go func() {
		defer close(scoped)
		for ev := range raw {
			mcpCfg, declared := app.config.Config().MCP[ev.Payload.Name]
			if !declared {
				continue
			}
			if !mcp.ChannelOptIn(mcpCfg, app.config.Overrides().EnabledChannels, ev.Payload.Name) {
				continue
			}
			select {
			case scoped <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()
	return scoped
}

// eventCoalesceKey keeps at most one pending message update per message
// for each slow app.events subscriber.
func eventCoalesceKey(ev pubsub.Event[tea.Msg]) string {
	if e, ok := ev.Payload.(pubsub.Event[message.Message]); ok {
		return message.CoalesceKey(e)
	}
	return ""
}

// subscribe fans a service's event stream into the shared app.events
// broker on app.serviceEventsWG, re-publishing each upstream event as a
// tea.Msg. Upstream must-deliver events stay must-deliver. The goroutine
// exits when ctx is cancelled or the upstream channel closes. It is a
// generic method (Go 1.27) so it can live in the App namespace while still
// inferring the upstream event type T.
func (app *App) subscribe[T any](
	ctx context.Context,
	name string,
	subscriber func(context.Context) <-chan pubsub.Event[T],
) {
	app.serviceEventsWG.Go(func() {
		subCh := subscriber(ctx)
		for {
			select {
			case event, ok := <-subCh:
				if !ok {
					slog.Debug("Subscription channel closed", "name", name)
					return
				}
				if event.MustDeliver {
					app.events.PublishMustDeliver(ctx, pubsub.UpdatedEvent, tea.Msg(event))
				} else {
					app.events.Publish(pubsub.UpdatedEvent, tea.Msg(event))
				}
			case <-ctx.Done():
				slog.Debug("Subscription cancelled", "name", name)
				return
			}
		}
	})
}

// subscribeMustDeliver is the bounded-blocking fan-in variant of
// [App.subscribe]: it re-publishes upstream events onto the shared
// app.events broker using PublishMustDeliver instead of Publish. Use
// this for terminal events that subscribers cannot tolerate losing —
// notably RunComplete, which is the authoritative end-of-run signal
// for `crush run`. A lossy fan-in here can drop the only terminal
// event and hang non-interactive clients waiting on it.
func (app *App) subscribeMustDeliver[T any](
	ctx context.Context,
	name string,
	subscriber func(context.Context) <-chan pubsub.Event[T],
) {
	app.serviceEventsWG.Go(func() {
		subCh := subscriber(ctx)
		for {
			select {
			case event, ok := <-subCh:
				if !ok {
					slog.Debug("Subscription channel closed", "name", name)
					return
				}
				app.events.PublishMustDeliver(ctx, pubsub.UpdatedEvent, tea.Msg(event))
			case <-ctx.Done():
				slog.Debug("Subscription cancelled", "name", name)
				return
			}
		}
	})
}

func (app *App) InitCoderAgent(ctx context.Context) error {
	return app.initCoderAgent(ctx, true)
}

// InitCoderAgentNonInteractive initializes the coder agent without
// interactive-only tools (e.g. question).
func (app *App) InitCoderAgentNonInteractive(ctx context.Context) error {
	return app.initCoderAgent(ctx, false)
}

func (app *App) initCoderAgent(ctx context.Context, interactive bool) error {
	coderAgentCfg := app.config.Config().Agents[config.AgentCoder]
	if coderAgentCfg.ID == "" {
		return fmt.Errorf("coder agent configuration is missing")
	}
	var err error
	app.AgentCoordinator, err = agent.NewCoordinator(ctx, agent.CoordinatorOptions{
		Config:           app.config,
		Sessions:         app.Sessions,
		Messages:         app.Messages,
		Permissions:      app.Permissions,
		Questions:        app.Questions,
		History:          app.History,
		FileTracker:      app.FileTracker,
		LSPManager:       app.LSPManager,
		Notify:           app.agentNotifications,
		RunComplete:      app.runCompletions,
		Wakeups:          app.wakeups,
		WakeupsScheduled: app.wakeupsScheduled,
		WakeupsCanceled:  app.wakeupsCanceled,
		Skills:           app.Skills,
		WorktreeManager:  app.worktreeManager,
		Search:           app.Search,
		HookRunner:       app.hookRunner,
		Interactive:      interactive,
		ShellOwner:       app,
	})
	if err != nil {
		slog.Error("Failed to create coder agent", "err", err)
		return err
	}
	app.memoryOnce.Do(func() { app.startMemoryExtractor(app.globalCtx) })
	return nil
}

// Subscribe sends events to the TUI as tea.Msgs.
func (app *App) Subscribe(program *tea.Program) {
	defer log.RecoverPanic("app.Subscribe", func() {
		slog.Info("TUI subscription panic: attempting graceful shutdown")
		program.Quit()
	})

	app.tuiWG.Add(1)
	tuiCtx, tuiCancel := context.WithCancel(app.globalCtx)
	app.cleanupFuncs = append(app.cleanupFuncs, func(context.Context) error {
		slog.Debug("Cancelling TUI message handler")
		tuiCancel()
		app.tuiWG.Wait()
		return nil
	})
	defer app.tuiWG.Done()

	events := app.events.Subscribe(tuiCtx)
	for {
		select {
		case <-tuiCtx.Done():
			slog.Debug("TUI message handler shutting down")
			return
		case ev, ok := <-events:
			if !ok {
				slog.Debug("TUI message channel closed")
				return
			}
			program.Send(ev.Payload)
		}
	}
}

// setupSearchIndexer keeps the full-text index in sync with message events
// and backfills it after a database migration creates the index.
func (app *App) setupSearchIndexer(ctx context.Context) {
	if app.Search == nil {
		return
	}

	app.serviceEventsWG.Go(func() {
		subCh := app.Messages.Subscribe(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-subCh:
				if !ok {
					return
				}
				switch ev.Type {
				case pubsub.CreatedEvent:
					if err := app.Search.Index(ctx, ev.Payload); err != nil {
						slog.Warn("Failed to index message for search", "message_id", ev.Payload.ID, "error", err)
					}
				case pubsub.UpdatedEvent:
					if !ev.Payload.IsFinished() {
						continue
					}
					if err := app.Search.Index(ctx, ev.Payload); err != nil {
						slog.Warn("Failed to update search index", "message_id", ev.Payload.ID, "error", err)
					}
				case pubsub.DeletedEvent:
					if err := app.Search.Remove(ctx, ev.Payload.ID); err != nil {
						slog.Warn("Failed to remove message from search index", "message_id", ev.Payload.ID, "error", err)
					}
				}
			}
		}
	})

	app.serviceEventsWG.Go(func() {
		needsReindex, err := app.Search.NeedsReindex(ctx)
		if err != nil {
			slog.Warn("Failed to inspect search index", "error", err)
			return
		}
		if !needsReindex {
			return
		}
		if err := app.Search.Reindex(ctx, nil); err != nil {
			slog.Warn("Failed to rebuild search index", "error", err)
		}
	})
}

// Shutdown performs a graceful shutdown of the application.
func (app *App) Shutdown() {
	start := time.Now()
	defer func() { slog.Debug("Shutdown took " + time.Since(start).String()) }()

	// First, cancel all agents and wait for them to finish. This must complete
	// before closing the DB so agents can finish writing their state.
	if app.AgentCoordinator != nil {
		app.AgentCoordinator.CancelAll()
	}
	app.fireSessionEnd()

	// Shared shutdown context for all timeout-bounded cleanup.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Drain any debounced message updates before the DB-close cleanup
	// runs in the parallel block below. message.Service buffers
	// streaming deltas (see internal/message/message.go) and we must
	// land them while the connection is still open.
	if app.Messages != nil {
		if err := app.Messages.FlushAll(shutdownCtx); err != nil {
			slog.Error("Failed to flush pending message updates on shutdown", "error", err)
		}
	}

	// Now run remaining cleanup tasks in parallel.
	var wg sync.WaitGroup

	// Send exit event
	wg.Go(func() {
		event.AppExited()
	})

	// Kill the background shells this app started. The shell manager is
	// shared by the whole process, and the server hosts one app per
	// workspace, so other workspaces' shells must keep running.
	wg.Go(func() {
		shell.GetBackgroundShellManager().KillOwned(shutdownCtx, app)
	})

	// Close herdr client to stop its background writer.
	app.herdrClient.Close()

	// Shutdown all LSP clients.
	wg.Go(func() {
		app.LSPManager.KillAll(shutdownCtx)
	})

	// Call all cleanup functions.
	for _, cleanup := range app.cleanupFuncs {
		if cleanup != nil {
			wg.Go(func() {
				if err := cleanup(shutdownCtx); err != nil {
					slog.Error("Failed to cleanup app properly on shutdown", "error", err)
				}
			})
		}
	}
	wg.Wait()
}

// checkForUpdates downloads a new release in the background. The running core
// keeps using the version it started with; the launcher activates the download
// on the next launch.
func (app *App) checkForUpdates(ctx context.Context) {
	checkCtx, cancel := context.WithTimeout(ctx, updateInstallTimeout)
	defer cancel()

	info, changed, err := update.Install(checkCtx, version.Version, update.Default)
	if err != nil {
		slog.Debug("Update check failed", "error", err)
		return
	}
	if !changed {
		return
	}
	app.events.Publish(pubsub.UpdatedEvent, UpdateAvailableMsg{
		CurrentVersion: info.Current,
		LatestVersion:  info.Latest,
		IsDevelopment:  info.IsDevelopment(),
	})
}

// updateCheckInterval is how often Star re-checks for a new release while it
// is running. The check uses GitHub's unauthenticated API (60 requests/hour
// per IP), so this stays well clear of that for a few concurrent instances.
const updateCheckInterval = 5 * time.Minute

// Downloading an asset can take much longer than the metadata check, especially
// on a slow connection. The context is cancelled when the app shuts down.
const updateInstallTimeout = 10 * time.Minute

// pollForUpdates downloads a new release immediately and then on every
// updateCheckInterval tick until ctx is cancelled. The result is published on
// the app event stream, so both the local TUI and an attached client see it.
func (app *App) pollForUpdates(ctx context.Context) {
	ticker := time.NewTicker(updateCheckInterval)
	defer ticker.Stop()

	app.checkForUpdates(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			app.checkForUpdates(ctx)
		}
	}
}
