package model

import (
	"context"
	"time"

	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/workspace"
)

// accountSessionLister is the optional workspace capability behind the
// merged session list: local sessions plus the account's cloud and team
// threads. AppWorkspace implements it; client/server mode does not, so the
// picker falls back to local sessions only.
type accountSessionLister interface {
	SessionList(ctx context.Context) ([]workspace.SessionListEntry, error)
}

// loadSessionList reads the merged session list for the picker off the UI
// goroutine.
func (m *UI) loadSessionList(ctx context.Context) ([]dialog.SessionEntry, error) {
	ws := m.com.Workspace
	if lister, ok := ws.(accountSessionLister); ok {
		entries, err := lister.SessionList(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]dialog.SessionEntry, len(entries))
		for i, entry := range entries {
			out[i] = dialog.SessionEntry{
				Session:    entry.Session,
				Location:   entry.Location,
				TeamThread: entry.Section == "team",
			}
			if entry.FromAccount {
				out[i].AccountThread = &dialog.AccountThreadRef{
					ThreadID: entry.ThreadID,
					Team:     entry.Team,
					ReadOnly: entry.ReadOnly,
				}
			}
		}
		return out, nil
	}
	sessions, err := ws.ListSessions(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]dialog.SessionEntry, len(sessions))
	for i, sess := range sessions {
		out[i] = dialog.SessionEntry{Session: sess, Location: "this device"}
	}
	return out, nil
}

// sessionListTimeout keeps a server or account API that never answers from
// leaving the picker loading.
const sessionListTimeout = 15 * time.Second
