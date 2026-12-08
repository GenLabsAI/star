package workspace

import (
	"context"

	"github.com/charmbracelet/crush/internal/sessionruntime"
)

// SessionRuntime returns the persisted record of where the session runs.
// It is an optional capability, probed by type assertion like cloudRunner,
// because a remote workspace keeps the session database on the server and
// cannot answer it here until that protocol carries the record.
func (w *AppWorkspace) SessionRuntime(ctx context.Context, sessionID string) (sessionruntime.Runtime, error) {
	if w.app == nil || w.app.SessionRuntime == nil {
		return sessionruntime.Runtime{}, sessionruntime.ErrNotFound
	}
	return w.app.SessionRuntime.Get(ctx, sessionID)
}
