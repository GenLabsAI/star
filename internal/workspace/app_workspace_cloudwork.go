package workspace

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/threads"
)

// Cloud work, read back from the account (GenLabsAI/star#42).
//
// A cloud turn runs on the cloud and the account records it, so the app
// that started it is a window, not the owner. These methods read that
// record: the list of cloud runs with their state, and the transcript of
// one, rebuilt into a local session so the normal chat renders it.

// CloudWork lists the account's cloud runs, newest activity first.
func (w *AppWorkspace) CloudWork(ctx context.Context) ([]threads.Work, error) {
	if w.app == nil || w.app.Threads == nil || !w.app.Threads.SignedIn() {
		return nil, errors.New("Cloud work needs a sign-in: run `star login`, or set DECA_API_KEY")
	}
	return w.app.Threads.CloudWork(ctx)
}

// OpenCloudWork returns the local session that shows an account thread,
// creating one when this machine has never seen the thread, and imports
// the turn's messages so its steps are readable.
func (w *AppWorkspace) OpenCloudWork(ctx context.Context, threadID, title string) (session.Session, error) {
	if w.app == nil || w.app.Threads == nil {
		return session.Session{}, errors.New("Cloud work needs a local workspace")
	}
	if !w.app.Threads.SignedIn() {
		return session.Session{}, errors.New("Cloud work needs a sign-in: run `star login`, or set DECA_API_KEY")
	}
	sessionID := w.app.Threads.SessionForThread(threadID)
	if sessionID == "" {
		name := strings.TrimSpace(title)
		if name == "" {
			name = "Cloud turn"
		}
		sess, err := w.app.CreateSession(ctx, name)
		if err != nil {
			return session.Session{}, fmt.Errorf("Failed to open the cloud turn: %w", err)
		}
		if err := w.app.Threads.BindThread(sess.ID, threadID, "cloud"); err != nil {
			return session.Session{}, fmt.Errorf("Failed to record where the cloud turn lives: %w", err)
		}
		sessionID = sess.ID
	}
	if w.app.SessionRuntime != nil {
		if err := w.app.SessionRuntime.SetCloudSession(ctx, sessionID, ""); err != nil {
			return session.Session{}, fmt.Errorf("Failed to record cloud mode: %w", err)
		}
	}
	// The hub stream owns the live view and the account thread records the
	// events, so a local append would duplicate them.
	w.app.Threads.SuspendRecording(sessionID)
	if _, err := w.app.Threads.ImportThread(ctx, threads.Raw(w.app.Messages), sessionID, threadID); err != nil {
		return session.Session{}, err
	}
	return w.app.Sessions.Get(ctx, sessionID)
}

// reattachCloudWork rejoins a cloud turn the account still holds open.
//
// A closed app does not lose the turn: the bridge pauses it and keeps every
// frame. Opening the turn asks the cloud for everything past the sequence
// this machine already applied, so the turn carries on and runs to its end
// instead of sitting at "running" forever. A finished or failed turn has
// nothing to rejoin and is left alone.
func (w *AppWorkspace) reattachCloudWork(ctx context.Context, sessionID, threadID string) {
	if w.app == nil || w.app.Threads == nil || !w.app.Threads.SignedIn() {
		return
	}
	work, active, err := w.app.Threads.ActiveRun(ctx, threadID)
	if err != nil {
		slog.Warn("Failed to read the cloud run before re-attaching", "error", err)
		return
	}
	if !active {
		return
	}
	opts, err := cloud.RunOptionsFromEnv(work.Model, "")
	if err != nil {
		slog.Warn("Cannot re-attach to the cloud turn", "error", err)
		return
	}
	opts.Repo = cloud.ResolveRepo(ctx, w.WorkingDir(), "")
	opts.ThreadID = threadID
	opts.RunID = work.RunID
	since := w.app.Threads.LastSequenceFor(sessionID)
	client := cloud.NewClient(opts.BaseURL, opts.UserToken, os.Getenv("DECA_AGENT_WORKER_TOKEN"))
	runCtx, cancel := context.WithCancel(context.Background())
	w.trackCloudRun(sessionID, cancel)
	if opts.Detached() {
		// The server records the detached turn; this client only renders it.
		w.app.Threads.SuspendRecording(sessionID)
	}
	slog.Info("Re-attaching to cloud work", "run", work.RunID, "since", since)
	go func() {
		defer w.untrackCloudRun(sessionID, cancel)
		// The caller already keeps a question watcher for this thread.
		// Re-attach can end before a waiting run does, so it must not
		// stop that watcher.
		if opts.Detached() {
			defer w.app.Threads.ResumeRecording(sessionID)
		}
		err := client.ResumeCloudSession(runCtx, w.app.Messages, w.app.RunCompletions(), sessionID, since, opts)
		if errors.Is(err, cloud.ErrCloudTurnGone) {
			slog.Info("The cloud turn is gone; nothing to re-attach", "run", work.RunID)
			return
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("Cloud re-attach ended", "error", err, "run", work.RunID)
		}
		if opts.Detached() {
			// The server settles a detached run when its prompt answers; a
			// local disconnect must not overwrite that state.
			return
		}
		// The transcript is written by the client that watches the turn,
		// so the client that watches it end also settles the run. Without
		// this the record would say "running" forever after a re-attach.
		state := threads.RunDone
		switch {
		case err != nil && errors.Is(err, context.Canceled):
			state = threads.RunStopped
		case err != nil:
			state = threads.RunFailed
		}
		if perr := w.app.Threads.FinishAccountRun(context.Background(), work.RunID, state); perr != nil {
			slog.Warn("Failed to settle the cloud run", "error", perr, "run", work.RunID)
		}
	}()
}

// CloudSyncSession pulls the newest account events into a session that
// already points at a thread, so a turn that finished while this app was
// closed appears when the session is opened. It does nothing for a
// session with no account thread or when signed out.
func (w *AppWorkspace) CloudSyncSession(ctx context.Context, sessionID string) {
	recorder := w.app.Threads
	if recorder == nil || !recorder.SignedIn() || sessionID == "" {
		return
	}
	threadID := recorder.ThreadIDFor(sessionID)
	if threadID == "" {
		return
	}
	if _, err := recorder.ImportThread(ctx, threads.Raw(w.app.Messages), sessionID, threadID); err != nil {
		slog.Warn("Failed to sync a cloud turn from the account", "error", err, "session", sessionID)
	}
	// A reloaded session can open on a waiting run. Check the thread's
	// saved question so the pending form appears in the normal chat view.
	w.startCloudQuestionWatch(sessionID, threadID, "")
}
