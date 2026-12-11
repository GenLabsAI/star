package workspace

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"

	"github.com/charmbracelet/crush/internal/harness"
	"github.com/charmbracelet/crush/internal/message"
)

// AgentRunHarness starts one turn through the Claude Code harness on this
// machine and returns once it is accepted, mirroring AgentRun's
// fire-and-forget contract. The turn streams into the local message store
// and ends with a RunComplete, so the spinner, esc, pending-turn echo and
// cancellation behave exactly like a native star turn.
func (w *AppWorkspace) AgentRunHarness(ctx context.Context, sessionID, prompt string, attachments ...message.Attachment) error {
	if w.app == nil || w.app.Messages == nil {
		return fmt.Errorf("The Claude Code harness needs a local workspace")
	}
	if err := harness.Available(); err != nil {
		return err
	}
	model := w.AgentSessionModel(sessionID)
	opts := harness.RunOptions{
		Dir:            w.WorkingDir(),
		DataDir:        w.store.Config().Options.DataDirectory,
		Model:          model.ModelCfg.Model,
		Provider:       string(model.ModelCfg.Provider),
		PermissionMode: harness.PermissionMode(),
		Permissions:    w.app.Permissions,
	}

	runCtx, cancel := context.WithCancel(context.Background())
	w.trackHarnessRun(sessionID, cancel)
	go func() {
		defer w.untrackHarnessRun(sessionID, cancel)
		if err := harness.RunSession(runCtx, w.app.Messages, w.app.RunCompletions(), sessionID, prompt, attachments, opts); err != nil {
			slog.Error("Claude Code harness turn failed", "error", err)
		}
	}()
	return nil
}

// AgentIsHarnessSessionBusy reports whether a harness turn is running for
// the session.
func (w *AppWorkspace) AgentIsHarnessSessionBusy(sessionID string) bool {
	w.harnessMu.Lock()
	defer w.harnessMu.Unlock()
	_, ok := w.harnessRuns[sessionID]
	return ok
}

// AgentIsHarnessBusy reports whether any harness turn is running.
func (w *AppWorkspace) AgentIsHarnessBusy() bool {
	w.harnessMu.Lock()
	defer w.harnessMu.Unlock()
	return len(w.harnessRuns) > 0
}

func (w *AppWorkspace) trackHarnessRun(sessionID string, cancel context.CancelFunc) {
	w.harnessMu.Lock()
	defer w.harnessMu.Unlock()
	if w.harnessRuns == nil {
		w.harnessRuns = make(map[string]context.CancelFunc)
	}
	if prev, ok := w.harnessRuns[sessionID]; ok {
		prev()
	}
	w.harnessRuns[sessionID] = cancel
}

func (w *AppWorkspace) untrackHarnessRun(sessionID string, cancel context.CancelFunc) {
	w.harnessMu.Lock()
	defer w.harnessMu.Unlock()
	if cur, ok := w.harnessRuns[sessionID]; ok && sameCancelRef(cur, cancel) {
		delete(w.harnessRuns, sessionID)
	}
}

// sameCancelRef compares cancel funcs by identity, so a stale deferred
// untrack cannot drop a newer run's entry.
func sameCancelRef(a, b context.CancelFunc) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}
