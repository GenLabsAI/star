package model

import (
	"context"
	"errors"
	"fmt"
	"image"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/stretchr/testify/require"

	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/workspace"
)

// pickerWorkspace records the session calls the Sessions picker makes.
type pickerWorkspace struct {
	workspace.Workspace

	sessions  []session.Session
	err       error
	listCalls int
}

func (w *pickerWorkspace) ListSessions(context.Context) ([]session.Session, error) {
	w.listCalls++
	return w.sessions, w.err
}

func (w *pickerWorkspace) AgentIsReady() bool { return false }

func newPickerTestUI(ws *pickerWorkspace) *UI {
	u := newTestUI()
	u.com.Workspace = ws
	u.dialog = dialog.NewOverlay()
	return u
}

func TestOpenSessionsDialogListsSessionsOutsideUpdate(t *testing.T) {
	t.Parallel()

	ws := &pickerWorkspace{sessions: []session.Session{
		{ID: "a", Title: "Alpha"},
		{ID: "b", Title: "Beta"},
	}}
	u := newPickerTestUI(ws)

	cmd := u.openSessionsDialog()
	require.Zero(t, ws.listCalls, "opening the picker must not list sessions inside Update")
	require.True(t, u.dialog.ContainsDialog(dialog.SessionsID), "the picker opens at once")
	require.NotNil(t, cmd)
	require.Nil(t, u.openSessionsDialog(), "a second request brings the open picker forward")

	// Keys typed while loading filter the list once it arrives.
	u.dialog.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	u.dialog.Update(tea.KeyPressMsg{Code: 'e', Text: "e"})
	msg := cmd()
	require.Equal(t, 1, ws.listCalls)
	u.Update(msg)
	action := u.dialog.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	selected, ok := action.(dialog.ActionSelectSession)
	require.True(t, ok, "Enter picks the session the typed filter matches, got %T", action)
	require.Equal(t, "b", selected.Session.ID)
}

// drawDialogs draws the open dialogs and returns the screen's text.
func drawDialogs(u *UI) string {
	scr := uv.NewScreenBuffer(100, 40)
	u.dialog.Draw(scr, image.Rect(0, 0, 100, 40))
	return scr.String()
}

func numberedSessions(n int) []session.Session {
	sessions := make([]session.Session, n)
	for i := range sessions {
		sessions[i] = session.Session{
			ID:    fmt.Sprintf("s%02d", i),
			Title: fmt.Sprintf("Session %02d", i),
		}
	}
	return sessions
}

func TestSessionsPickerShowsCurrentSessionOnceLoaded(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		sessions []session.Session
		current  string
		want     string
	}{
		{"current near the top", numberedSessions(40), "s01", "Session 01"},
		{"current deep in the list", numberedSessions(40), "s30", "Session 30"},
		{"no sessions", nil, "", "No sessions yet."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			u := newPickerTestUI(&pickerWorkspace{sessions: tt.sessions})
			if tt.current != "" {
				u.session = &session.Session{ID: tt.current}
			}
			cmd := u.openSessionsDialog()
			require.Contains(t, drawDialogs(u), "Loading sessions…")

			u.Update(cmd())
			screen := drawDialogs(u)
			require.Contains(t, screen, tt.want)
			require.NotContains(t, screen, "Loading sessions…")
		})
	}
}

func TestSessionsLoadErrorClosesPicker(t *testing.T) {
	t.Parallel()

	u := newPickerTestUI(&pickerWorkspace{err: errors.New("database is locked")})
	u.Update(u.openSessionsDialog()())
	require.False(t, u.dialog.ContainsDialog(dialog.SessionsID))
}

// accountPickerWorkspace returns a merged local + account list and records
// which account thread the picker asks to open.
func (w *accountPickerWorkspace) SessionList(context.Context) ([]workspace.SessionListEntry, error) {
	w.listCalls++
	return w.entries, w.err
}

func (w *accountPickerWorkspace) CloudWork(context.Context) ([]threads.Work, error) {
	return nil, nil
}

func (w *accountPickerWorkspace) OpenCloudWork(_ context.Context, threadID, _ string) (session.Session, error) {
	w.opened = append(w.opened, "cloud:"+threadID)
	return session.Session{ID: "local-opened"}, nil
}

func (w *accountPickerWorkspace) OpenTeamThread(_ context.Context, threadID, _ string) (session.Session, threads.Access, error) {
	w.opened = append(w.opened, "team:"+threadID)
	return session.Session{ID: "local-opened"}, threads.Access{Team: "Alpha"}, nil
}

type accountPickerWorkspace struct {
	pickerWorkspace
	entries []workspace.SessionListEntry
	opened  []string
}

// TestSessionsPickerShowsLocalCloudAndTeamTogether covers the merged picker:
// one list holds the local session, an account cloud thread and a team
// thread, each marked where it lives. Selecting a thread that never ran on
// this device opens it from the account in the normal chat view.
func TestSessionsPickerShowsLocalCloudAndTeamTogether(t *testing.T) {
	t.Parallel()

	ws := &accountPickerWorkspace{entries: []workspace.SessionListEntry{
		{Session: session.Session{ID: "local-1", Title: "Local notes", UpdatedAt: 400}, Origin: workspace.SessionOriginDevice, Location: "this device", Section: "yours"},
		{Session: session.Session{ID: "thread:c1", Title: "Cloud answer", UpdatedAt: 300}, Origin: workspace.SessionOriginCloud, Location: "cloud", ThreadID: "c1", Section: "yours", FromAccount: true},
		{Session: session.Session{ID: "thread:t1", Title: "Shared fixes", UpdatedAt: 200}, Origin: workspace.SessionOriginTeam, Location: "team Alpha", ThreadID: "t1", Team: "Alpha", Section: "team", FromAccount: true},
	}}
	u := newPickerTestUI(&pickerWorkspace{})
	u.com.Workspace = ws

	cmd := u.openSessionsDialog()
	u.Update(cmd())
	screen := drawDialogs(u)
	require.Contains(t, screen, "[this device] Local notes")
	require.Contains(t, screen, "[cloud] Cloud answer")
	require.NotContains(t, screen, "[team Alpha] Shared fixes", "team threads stay hidden by default")

	// The team filter shows team threads again.
	u.dialog.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	screen = drawDialogs(u)
	require.Contains(t, screen, "[team Alpha] Shared fixes")

	// Row 2 is the cloud thread. Selecting it asks the workspace to open it
	// from the account, and that session opens in the normal chat view.
	u.dialog.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	action := u.dialog.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	selected, ok := action.(dialog.ActionSelectSession)
	require.True(t, ok, "expected a session action, got %T", action)
	require.NotNil(t, selected.AccountThread)
	require.Equal(t, "c1", selected.AccountThread.ThreadID)
	openCmd := u.handleDialogAction(selected)
	require.NotNil(t, openCmd)
	openMsg := openCmd()
	msg, ok := openMsg.(cloudWorkOpenedMsg)
	require.True(t, ok, "expected the cloud open message, got %T", openMsg)
	require.NoError(t, msg.err)
	require.Equal(t, "c1", msg.threadID)
	require.Equal(t, []string{"cloud:c1"}, ws.opened)

	// Row 3 is a team thread; it opens through the team route and carries
	// the server's access so read-only roles stay refused.
	u.Update(u.openSessionsDialog()())
	u.dialog.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	u.dialog.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	u.dialog.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	action = u.dialog.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	selected, ok = action.(dialog.ActionSelectSession)
	require.True(t, ok)
	require.Equal(t, "t1", selected.AccountThread.ThreadID)
	require.Equal(t, "Alpha", selected.AccountThread.Team)
	openCmd = u.handleDialogAction(selected)
	openMsg = openCmd()
	msg, ok = openMsg.(cloudWorkOpenedMsg)
	require.True(t, ok)
	require.NoError(t, msg.err)
	require.True(t, msg.hasAccess)
	require.Equal(t, "Alpha", msg.access.Team)
	require.Equal(t, []string{"cloud:c1", "team:t1"}, ws.opened)
}

// A [local, read-only] row keeps its read-only flag so opening it can show
// the notice before the hub answers.
func TestSessionsPickerCarriesLocalReadOnlyFlag(t *testing.T) {
	t.Parallel()

	ws := &accountPickerWorkspace{entries: []workspace.SessionListEntry{
		{Session: session.Session{ID: "thread:l1", Title: "Local probe"}, Origin: workspace.SessionOriginCloud, Location: "local, read-only", ThreadID: "l1", Section: "yours", FromAccount: true, ReadOnly: true},
	}}
	u := newPickerTestUI(&pickerWorkspace{})
	u.com.Workspace = ws

	entries, err := u.loadSessionList(context.Background())
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.NotNil(t, entries[0].AccountThread)
	require.Equal(t, "l1", entries[0].AccountThread.ThreadID)
	require.True(t, entries[0].AccountThread.ReadOnly)
}

func TestSessionsLoadOnlyFillsItsPicker(t *testing.T) {
	t.Parallel()

	t.Run("closed", func(t *testing.T) {
		t.Parallel()

		u := newPickerTestUI(&pickerWorkspace{sessions: numberedSessions(1)})
		late := u.openSessionsDialog()
		u.handleKeyPressMsg(tea.KeyPressMsg{Code: tea.KeyEscape})
		u.openQuitDialog()
		u.Update(late())
		require.False(t, u.dialog.ContainsDialog(dialog.SessionsID), "a late list must not reopen the picker")
		require.Equal(t, dialog.QuitID, u.dialog.DialogLast().ID())
	})

	for _, tt := range []struct {
		name string
		err  error
	}{
		{"reopened, earlier list", nil},
		{"reopened, earlier error", errors.New("context deadline exceeded")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ws := &pickerWorkspace{}
			u := newPickerTestUI(ws)
			first := u.openSessionsDialog()
			u.handleKeyPressMsg(tea.KeyPressMsg{Code: tea.KeyEscape})
			second := u.openSessionsDialog()

			ws.sessions = []session.Session{{ID: "stale", Title: "Stale"}}
			ws.err = tt.err
			u.Update(first())
			require.Contains(t, drawDialogs(u), "Loading sessions…", "the reopened picker waits for its own list")

			ws.sessions = []session.Session{{ID: "a", Title: "Alpha"}}
			ws.err = nil
			u.Update(second())
			screen := drawDialogs(u)
			require.Contains(t, screen, "Alpha")
			require.NotContains(t, screen, "Stale")
		})
	}
}
