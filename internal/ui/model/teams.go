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
	TeamMembers(ctx context.Context, teamID string) ([]threads.TeamMember, error)
	CreateTeam(ctx context.Context, name string) (threads.Team, error)
	CreateTeamInvite(ctx context.Context, teamID, email, role string) (threads.Invite, error)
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

type teamsLoadedMsg struct {
	teams    []threads.Team
	projects map[string][]threads.TeamProject
	members  map[string][]threads.TeamMember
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
		if len(fields) < 2 {
			return true, util.ReportInfo("Use /teams invite <team id> <email> [member|admin|viewer] to make an invite link for one email.")
		}
		role := threads.RoleMember
		if len(fields) > 2 {
			role = fields[2]
		}
		return true, m.createTeamInviteCmd(fields[0], fields[1], role)
	case strings.HasPrefix(trimmed, "/teams open "):
		id := strings.TrimSpace(strings.TrimPrefix(trimmed, "/teams open "))
		if id == "" {
			return true, util.ReportInfo("Use /teams open <thread id>.")
		}
		return true, m.openTeamThreadByID(id)
	case strings.HasPrefix(trimmed, "/teams accept "):
		link := strings.TrimSpace(strings.TrimPrefix(trimmed, "/teams accept "))
		return true, m.acceptTeamInviteCmd(link)
	case strings.HasPrefix(trimmed, "/teams "):
		return true, util.ReportInfo("Use /teams to see your teams, /teams create <name>, /teams invite <team id> <email> [role], /teams open <thread id>, or /teams accept <link>.")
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
		members := make(map[string][]threads.TeamMember, len(teams))
		for _, team := range teams {
			items, perr := ws.TeamProjects(ctx, team.ID)
			if perr != nil {
				return teamsLoadedMsg{err: perr}
			}
			projects[team.ID] = items
			people, merr := ws.TeamMembers(ctx, team.ID)
			if merr != nil {
				return teamsLoadedMsg{err: merr}
			}
			members[team.ID] = people
		}
		return teamsLoadedMsg{teams: teams, projects: projects, members: members}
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

func (m *UI) createTeamInviteCmd(teamID, email, role string) tea.Cmd {
	ws := m.teamFor()
	if ws == nil {
		return util.ReportError(errors.New("Teams need a local workspace."))
	}
	return func() tea.Msg {
		invite, err := ws.CreateTeamInvite(context.Background(), teamID, email, role)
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
		ctx := context.Background()
		accepted, err := ws.AcceptTeamInvite(ctx, link)
		if err != nil {
			return teamCommandMsg{err: err}
		}
		name := accepted.Team.Name
		if name == "" && accepted.Team.ID != "" {
			if teams, terr := ws.Teams(ctx); terr == nil {
				for _, team := range teams {
					if team.ID == accepted.Team.ID {
						name = team.Name
						break
					}
				}
			}
		}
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
		m.dialog.OpenDialog(dialog.NewTeams(m.com, msg.teams, msg.projects, msg.members))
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
			m.dialog.OpenDialog(dialog.NewTeamInvite(m.com, msg.invite.Link(""), msg.invite.Email))
			return nil, true
		}
		if msg.message != "" {
			return util.ReportInfo(msg.message), true
		}
		return nil, true
	}
	return nil, false
}
