package workspace

import (
	"context"
	"errors"

	"github.com/charmbracelet/crush/internal/threads"
)

// Share thread links (GenLabsAI/star#44).

// ShareThread creates or updates the active share link for the session's
// account thread and returns its URL.
func (w *AppWorkspace) ShareThread(ctx context.Context, sessionID, role string) (threads.Share, error) {
	if w.app == nil || w.app.Threads == nil {
		return threads.Share{}, errors.New("Sharing needs a local workspace")
	}
	if !w.app.Threads.SignedIn() {
		return threads.Share{}, threads.ErrShareNeedsSignIn
	}
	return w.app.Threads.ShareThread(ctx, sessionID, role)
}

// RevokeThreadShare turns off the session's share link immediately.
func (w *AppWorkspace) RevokeThreadShare(ctx context.Context, sessionID string) (bool, error) {
	if w.app == nil || w.app.Threads == nil {
		return false, errors.New("Sharing needs a local workspace")
	}
	if !w.app.Threads.SignedIn() {
		return false, threads.ErrShareNeedsSignIn
	}
	return w.app.Threads.RevokeThreadShare(ctx, sessionID)
}
