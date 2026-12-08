package app

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"charm.land/fantasy"
	"github.com/charmbracelet/crush/internal/memory"
)

// agentSessionSeparator marks a session that belongs to a subagent rather
// than to the user. Those transcripts are part of a parent turn, which is
// extracted on its own, so they must not be extracted twice.
const agentSessionSeparator = "$$"

// startMemoryExtractor listens for finished turns and captures what they
// learned into the knowledge store.
//
// It reads finished turns from the same authoritative RunComplete signal
// the other clients use, so it sees a turn exactly when it is over and
// every message is flushed. It is started once per app, after the coder
// agent exists, and stops with the app's context.
func (app *App) startMemoryExtractor(ctx context.Context) {
	stores := memory.NewStores(app.config.WorkingDir(), app.config.Config().Options.DataDirectory)

	// Resolve the account once at start. Signed out, the local files stay
	// the only store. Signed in, refresh the cache from the account before
	// the first prompt is built, so a note a cloud run wrote is already
	// here. A failure never blocks the app: the cache is still complete.
	if err := stores.AttachAccount(ctx); err != nil {
		slog.Info("Memory stays on this machine", "reason", err)
	} else if stores.AccountSignedIn() {
		go func() {
			result, err := stores.Sync(ctx)
			if err != nil {
				slog.Warn("Account memory sync failed; local notes are unchanged", "error", err)
				return
			}
			slog.Info("Account memory sync finished",
				"uploaded", result.Uploaded,
				"downloaded", result.Downloaded,
				"keptLocal", result.KeptLocal,
				"removed", result.Removed,
				"pending", len(result.Pending))
		}()
	}

	// The small model is resolved per extraction rather than captured:
	// credentials and model selection can change while the app runs.
	resolve := func(context.Context) (fantasy.LanguageModel, string, error) {
		coordinator := app.AgentCoordinator
		if coordinator == nil {
			return nil, "", errors.New("agent not initialized")
		}
		small := coordinator.SmallModel()
		if small.Model == nil {
			return nil, "", errors.New("no small model configured")
		}
		return small.Model, small.ModelCfg.Model, nil
	}

	extractor := memory.NewExtractor(stores, app.Messages, resolve)
	completions := app.runCompletions.Subscribe(ctx)

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-completions:
				if !ok {
					return
				}
				run := event.Payload
				if run.Error != "" || run.Cancelled {
					continue
				}
				if run.SessionID == "" || strings.Contains(run.SessionID, agentSessionSeparator) {
					continue
				}
				result, err := extractor.Consider(ctx, memory.Trigger{
					SessionID: run.SessionID,
					MessageID: run.MessageID,
					Failed:    run.Error != "",
					Cancelled: run.Cancelled,
				})
				if err != nil {
					// Memory is a convenience: a failed capture must never
					// surface as a turn error.
					slog.Debug("Skipped memory extraction", "session", run.SessionID, "error", err)
					continue
				}
				// A refused credential is never silent: it is logged at
				// warning level with the note name and the kind of secret,
				// never the value, even when nothing else was saved.
				if len(result.Refused) > 0 {
					slog.Warn("Memory refused notes that looked like credentials",
						"session", run.SessionID, "notes", strings.Join(result.Refused, ", "))
				}
				if len(result.Saved) > 0 {
					slog.Info("Memory extraction finished", "session", run.SessionID, "saved", len(result.Saved), "dropped", len(result.Dropped))
				}
			}
		}
	}()
}
