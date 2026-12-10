package workspace

// A terminal on the cloud machine a thread's run lives on
// (GenLabsAI/star#54).
//
// The workspace owns the account records behind the terminal: it makes
// sure the chat has a thread and a run on the API, then asks for a
// terminal scoped to that run. The run id is cached per chat so every
// open and close lands on the same run record instead of creating a new
// one per key press.

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/charmbracelet/crush/internal/cloud"
)

// CloudTerminalOpen opens a terminal on the run behind the session. It
// creates the account thread and run on first use, then asks the API for
// a scoped, short-lived terminal session. The returned connection is
// attached to the relay and is ready for keystrokes.
func (w *AppWorkspace) CloudTerminalOpen(ctx context.Context, sessionID string, cols, rows int) (cloud.RunTerminal, *cloud.TerminalConn, error) {
	if w.app == nil {
		return cloud.RunTerminal{}, nil, fmt.Errorf("Cloud terminal needs a local workspace")
	}
	client := cloud.NewClient(cloud.APIBaseURL(), os.Getenv("DECA_API_KEY"), os.Getenv("DECA_AGENT_WORKER_TOKEN"))

	runID, err := w.ensureCloudRun(ctx, client, sessionID)
	if err != nil {
		return cloud.RunTerminal{}, nil, err
	}
	term, err := client.OpenRunTerminal(ctx, runID, cols, rows)
	if err != nil {
		return cloud.RunTerminal{}, nil, err
	}
	conn, err := client.DialRunTerminal(ctx, term)
	if err != nil {
		// The relay session exists and was recorded as open; close it so
		// a failed dial does not leave a shell running with no viewer.
		_ = client.CloseRunTerminal(context.Background(), runID, term.SessionID)
		return cloud.RunTerminal{}, nil, err
	}
	slog.Info("Cloud terminal open", "run", runID, "session", term.SessionID)
	return term, conn, nil
}

// CloudTerminalDial re-attaches to a terminal that is still open on the
// relay. The scoped token and relay session are the same ones the open
// returned, so a dropped viewer reconnects to the same shell and gets
// the buffered output back.
func (w *AppWorkspace) CloudTerminalDial(ctx context.Context, term cloud.RunTerminal) (*cloud.TerminalConn, error) {
	client := cloud.NewClient(cloud.APIBaseURL(), os.Getenv("DECA_API_KEY"), os.Getenv("DECA_AGENT_WORKER_TOKEN"))
	return client.DialRunTerminal(ctx, term)
}

// CloudTerminalClose closes one terminal and records the close on the
// run. The run id comes from the open handle; the cache is only a
// fallback for a caller that lost it.
func (w *AppWorkspace) CloudTerminalClose(ctx context.Context, sessionID, runID, terminalSessionID string) error {
	if terminalSessionID == "" {
		return nil
	}
	if runID == "" {
		runID = w.cloudRunFor(sessionID)
	}
	if runID == "" {
		return nil
	}
	client := cloud.NewClient(cloud.APIBaseURL(), os.Getenv("DECA_API_KEY"), os.Getenv("DECA_AGENT_WORKER_TOKEN"))
	if err := client.CloseRunTerminal(ctx, runID, terminalSessionID); err != nil {
		return err
	}
	slog.Info("Cloud terminal closed", "run", runID, "session", terminalSessionID)
	return nil
}

// ensureCloudRun returns the cached run for a chat, or creates the
// thread and run on first use. The project key is the repository the
// thread belongs to; a workspace without a GitHub remote still gets a
// valid local key so a terminal can open.
func (w *AppWorkspace) ensureCloudRun(ctx context.Context, client *cloud.Client, sessionID string) (string, error) {
	if runID := w.cloudRunFor(sessionID); runID != "" {
		return runID, nil
	}

	repo := cloud.ResolveRepo(ctx, w.WorkingDir(), "")
	projectKey := cloud.ProjectKey(repo)

	w.cloudMu.Lock()
	threadID := w.cloudThreads[sessionID]
	w.cloudMu.Unlock()
	if threadID == "" {
		thread, err := client.CreateThread(ctx, projectKey, w.cloudThreadTitle(sessionID))
		if err != nil {
			return "", fmt.Errorf("Cloud terminal could not create its account thread: %w", err)
		}
		threadID = thread.ID
		w.cloudMu.Lock()
		if w.cloudThreads == nil {
			w.cloudThreads = make(map[string]string)
		}
		w.cloudThreads[sessionID] = threadID
		w.cloudMu.Unlock()
	}

	model := w.AgentSessionModel(sessionID)
	run, err := client.CreateRun(ctx, threadID, "deca cloud", model.ModelCfg.Model)
	if err != nil {
		return "", fmt.Errorf("Cloud terminal could not create its run: %w", err)
	}
	w.cloudMu.Lock()
	if w.cloudRunIDs == nil {
		w.cloudRunIDs = make(map[string]string)
	}
	w.cloudRunIDs[sessionID] = run.ID
	w.cloudMu.Unlock()
	return run.ID, nil
}

// cloudRunFor reads the cached run id for a chat.
func (w *AppWorkspace) cloudRunFor(sessionID string) string {
	w.cloudMu.Lock()
	defer w.cloudMu.Unlock()
	return w.cloudRunIDs[sessionID]
}

// cloudThreadTitle names the account thread after the chat when the
// store has a title, so the trail is readable later.
func (w *AppWorkspace) cloudThreadTitle(sessionID string) string {
	if w.app == nil || w.app.Sessions == nil {
		return ""
	}
	sess, err := w.app.Sessions.Get(context.Background(), sessionID)
	if err != nil {
		return ""
	}
	return sess.Title
}
