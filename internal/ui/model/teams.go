package model

// Team commands and dialogs in the Star terminal (GenLabsAI/star#105).
// The normal chat view stays the only chat view: a team thread opens in
// it, and the role the server returned decides whether the user can
// prompt or answer. A viewer gets one plain sentence that they can only
// read.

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

// teamWorkspace is the optional workspace capability behind teams. The
// AppWorkspace implements it; client/server mode does not.
type teamWorkspace interface {
	Teams(ctx context.Context) ([]threads.Team, error)
	TeamProjects(ctx context.Context, teamID string) ([]threads.TeamProject, error)
	TeamThreads(ctx context.Context, teamID string) ([]threads.Thread, error)
	CreateTeam(ctx context.Context, name string) (threads.Team, error)
	CreateTeamInvite(ctx context.Context, teamID, role string) (threads.Invite, error)
	AcceptTeamInvite(ctx context.Context, tokenOrLink string) (threads.AcceptedInvite, error)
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
	text := "Team thread"
	switch {
	case team != "" && role != "":
		text = team + " · " + role
	case team != "":
		text = team
	case role != "":
		text = role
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

type teamsLoadedMsg struct {
	teams    []threads.Team
	projects map[string][]threads.TeamProject
	err      error
}

type teamThreadsLoadedMsg struct {
	teamName   string
	projectKey string
	items      []threads.Thread
	err        error
}

type teamCommandMsg struct {
	message  string
	invite   *threads.Invite
	accepted *threads.AcceptedInvite
	err      error
}

// handleTeamsSubmit intercepts /teams commands. It reports whether the
// content was a team command.
func (m *UI) handleTeamsSubmit(trimmed string) (bool, tea.Cmd) {
	switch {
	case trimmed == "/teams" || trimmed == "/teams list":
		return true, m.openTeams()
	case strings.HasPrefix(trimmed, "/teams create "):
		name := strings.TrimSpace(strings.TrimPrefix(trimmed, "/teams create "))
		return true, m.createTeamCmd(name)
	case strings.HasPrefix(trimmed, "/teams invite "):
		fields := strings.Fields(strings.TrimPrefix(trimmed, "/teams invite "))
		if len(fields) == 0 {
			return true, util.ReportInfo("Use /teams invite <team id> [admin] to make an invite link.")
		}
		role := threads.RoleMember
		if len(fields) > 1 {
			role = fields[1]
		}
		return true, m.createTeamInviteCmd(fields[0], role)
	case strings.HasPrefix(trimmed, "/teams accept "):
		link := strings.TrimSpace(strings.TrimPrefix(trimmed, "/teams accept "))
		return true, m.acceptTeamInviteCmd(link)
	case strings.HasPrefix(trimmed, "/teams "):
		return true, util.ReportInfo("Use /teams to see your teams, /teams create <name>, /teams invite <team id> [admin], or /teams accept <link>.")
	}
	return false, nil
}

// openTeams reads the account's teams and projects off the UI goroutine.
func (m *UI) openTeams() tea.Cmd {
	ws := m.teamFor()
	if ws == nil {
		return util.ReportError(errors.New("Teams need a local workspace."))
	}
	return func() tea.Msg {
		ctx := context.Background()
		teams, err := ws.Teams(ctx)
		if err != nil {
			return teamsLoadedMsg{err: err}
		}
		projects := make(map[string][]threads.TeamProject, len(teams))
		for _, team := range teams {
			items, perr := ws.TeamProjects(ctx, team.ID)
			if perr != nil {
				return teamsLoadedMsg{err: perr}
			}
			projects[team.ID] = items
		}
		return teamsLoadedMsg{teams: teams, projects: projects}
	}
}

// openTeamProject lists one team project's threads and opens the list.
func (m *UI) openTeamProject(teamID, teamName, projectKey string) tea.Cmd {
	ws := m.teamFor()
	if ws == nil {
		return util.ReportError(errors.New("Teams need a local workspace."))
	}
	return func() tea.Msg {
		items, err := ws.TeamThreads(context.Background(), teamID)
		if err != nil {
			return teamThreadsLoadedMsg{err: err}
		}
		if projectKey != "" {
			filtered := make([]threads.Thread, 0, len(items))
			for _, item := range items {
				if item.ProjectKey == projectKey {
					filtered = append(filtered, item)
				}
			}
			items = filtered
		}
		return teamThreadsLoadedMsg{teamName: teamName, projectKey: projectKey, items: items}
	}
}

func (m *UI) createTeamCmd(name string) tea.Cmd {
	ws := m.teamFor()
	if ws == nil {
		return util.ReportError(errors.New("Teams need a local workspace."))
	}
	return func() tea.Msg {
		team, err := ws.CreateTeam(context.Background(), name)
		if err != nil {
			return teamCommandMsg{err: err}
		}
		return teamCommandMsg{message: "Made team " + team.Name + " (" + team.ID + ")."}
	}
}

func (m *UI) createTeamInviteCmd(teamID, role string) tea.Cmd {
	ws := m.teamFor()
	if ws == nil {
		return util.ReportError(errors.New("Teams need a local workspace."))
	}
	return func() tea.Msg {
		invite, err := ws.CreateTeamInvite(context.Background(), teamID, role)
		if err != nil {
			return teamCommandMsg{err: err}
		}
		return teamCommandMsg{invite: &invite, message: "Invite link: " + invite.Link("")}
	}
}

func (m *UI) acceptTeamInviteCmd(link string) tea.Cmd {
	ws := m.teamFor()
	if ws == nil {
		return util.ReportError(errors.New("Teams need a local workspace."))
	}
	return func() tea.Msg {
		accepted, err := ws.AcceptTeamInvite(context.Background(), link)
		if err != nil {
			return teamCommandMsg{err: err}
		}
		name := accepted.Team.Name
		if name == "" {
			name = accepted.Team.ID
		}
		role := accepted.Role
		if role == "" {
			role = threads.RoleMember
		}
		return teamCommandMsg{accepted: &accepted, message: "Joined team " + name + " as " + role + "."}
	}
}

// handleTeamsMsg applies team messages in Update.
func (m *UI) handleTeamsMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case teamsLoadedMsg:
		if msg.err != nil {
			return util.ReportError(msg.err), true
		}
		m.dialog.OpenDialog(dialog.NewTeams(m.com, msg.teams, msg.projects))
		return nil, true
	case teamThreadsLoadedMsg:
		if msg.err != nil {
			return util.ReportError(msg.err), true
		}
		m.dialog.OpenDialog(dialog.NewTeamThreads(m.com, msg.teamName, msg.items))
		return nil, true
	case teamCommandMsg:
		if msg.err != nil {
			return util.ReportError(msg.err), true
		}
		if msg.invite != nil {
			m.dialog.OpenDialog(dialog.NewTeamInvite(m.com, msg.invite.Link("")))
			return nil, true
		}
		if msg.message != "" {
			return util.ReportInfo(msg.message), true
		}
		return nil, true
	}
	return nil, false
}
