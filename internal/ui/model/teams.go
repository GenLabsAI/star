package model

// Team view in the Star terminal (GenLabsAI/star#105).
// All team management happens on the website. The terminal lists the
// account's team threads, with the team name on each, and opens the
// chosen thread in the normal chat view. The role the server returned
// decides whether the user can prompt or answer. A viewer gets one
// plain sentence that they can only read.

import (
	"context"
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/ui/util"
	"github.com/charmbracelet/x/ansi"
)

// teamWorkspace is the optional workspace capability behind the team
// thread view. The AppWorkspace implements it; client/server mode does
// not.
type teamWorkspace interface {
	Teams(ctx context.Context) ([]threads.Team, error)
	TeamThreads(ctx context.Context, teamID string) ([]threads.Thread, error)
}

func (m *UI) teamFor() teamWorkspace {
	if m.com == nil || m.com.Workspace == nil {
		return nil
	}
	ws, _ := m.com.Workspace.(teamWorkspace)
	return ws
}

func (m *UI) setTeamAccess(sessionID string, access threads.Access) {
	if sessionID == "" {
		return
	}
	if m.teamAccess == nil {
		m.teamAccess = make(map[string]threads.Access)
	}
	m.teamAccess[sessionID] = access
}

// teamLine is the sidebar line for a team thread: the team name and the
// caller's role, so the role the server sent is always visible in the
// normal chat view. Empty for any other session.
func (m *UI) teamLine(width int) string {
	if m.session == nil {
		return ""
	}
	access, ok := m.teamAccess[m.session.ID]
	if !ok {
		return ""
	}
	role := strings.TrimSpace(access.Role)
	team := strings.TrimSpace(access.Team)
	visibility := access.VisibilityLabel()
	parts := make([]string, 0, 3)
	if team != "" {
		parts = append(parts, team)
	}
	if role != "" {
		parts = append(parts, role)
	}
	if visibility != "" {
		parts = append(parts, visibility)
	}
	text := "Team thread"
	if len(parts) > 0 {
		text = strings.Join(parts, " · ")
	}
	if width <= 0 {
		return text
	}
	return m.com.Styles.Sidebar.WorkingDir.Render(ansi.Truncate(text, width, "…"))
}

// teamPromptRefusal returns the plain refusal when the session belongs
// to a team thread the caller may only read. Empty means prompting is
// allowed.
func (m *UI) teamPromptRefusal(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	access, ok := m.teamAccess[sessionID]
	if !ok {
		return ""
	}
	if access.CanPrompt() {
		return ""
	}
	return access.RefusalMessage()
}

// teamAnswerRefusal returns the plain refusal when the caller may not
// answer a run or a question in this team thread.
func (m *UI) teamAnswerRefusal(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	access, ok := m.teamAccess[sessionID]
	if !ok {
		return ""
	}
	if access.CanAnswer() {
		return ""
	}
	return access.RefusalMessage()
}

type teamThreadsLoadedMsg struct {
	items []dialog.TeamThreadItem
	err   error
}

// handleTeamsSubmit intercepts /teams commands. It reports whether the
// content was a team command.
func (m *UI) handleTeamsSubmit(trimmed string) (bool, tea.Cmd) {
	switch {
	case trimmed == "/teams" || trimmed == "/teams list":
		return true, m.openTeams()
	case strings.HasPrefix(trimmed, "/teams open "):
		id := strings.TrimSpace(strings.TrimPrefix(trimmed, "/teams open "))
		if id == "" {
			return true, util.ReportInfo("Use /teams open <thread id>.")
		}
		return true, m.openTeamThreadByID(id)
	case strings.HasPrefix(trimmed, "/teams "):
		return true, util.ReportInfo("Use /teams to see your team threads, or /teams open <thread id>. Manage teams and invites on genlabs.dev/star.")
	}
	return false, nil
}

// openTeams reads the account's team threads off the UI goroutine.
func (m *UI) openTeams() tea.Cmd {
	ws := m.teamFor()
	if ws == nil {
		return util.ReportError(errors.New("Teams need a local workspace."))
	}
	return func() tea.Msg {
		ctx := context.Background()
		teams, err := ws.Teams(ctx)
		if err != nil {
			return teamThreadsLoadedMsg{err: err}
		}
		items := make([]dialog.TeamThreadItem, 0)
		for _, team := range teams {
			list, terr := ws.TeamThreads(ctx, team.ID)
			if terr != nil {
				return teamThreadsLoadedMsg{err: terr}
			}
			name := strings.TrimSpace(team.Name)
			if name == "" {
				name = team.ID
			}
			for _, thread := range list {
				items = append(items, dialog.TeamThreadItem{Thread: thread, Team: name})
			}
		}
		return teamThreadsLoadedMsg{items: items}
	}
}

// openTeamThreadByID opens any thread the caller can access, including a
// private team thread the caller owns or was added to directly. A
// private thread the caller cannot open comes back as a plain refusal.
func (m *UI) openTeamThreadByID(threadID string) tea.Cmd {
	lister := m.cloudWorkFor()
	if lister == nil {
		return util.ReportError(errors.New("Teams need a local workspace."))
	}
	return func() tea.Msg {
		sess, access, err := lister.OpenTeamThread(context.Background(), threadID, "Team thread")
		return cloudWorkOpenedMsg{sessionID: sess.ID, threadID: threadID, access: access, hasAccess: true, err: err}
	}
}

// handleTeamsMsg applies team messages in Update.
func (m *UI) handleTeamsMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case teamThreadsLoadedMsg:
		if msg.err != nil {
			return util.ReportError(msg.err), true
		}
		m.dialog.OpenDialog(dialog.NewTeamThreads(m.com, msg.items))
		return nil, true
	}
	return nil, false
}
