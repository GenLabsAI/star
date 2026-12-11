package workspace

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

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
	if _, err := w.app.Threads.ImportThread(ctx, threads.Raw(w.app.Messages), sessionID, threadID); err != nil {
		return session.Session{}, err
	}
	return w.app.Sessions.Get(ctx, sessionID)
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
}
