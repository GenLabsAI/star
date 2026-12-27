package dialog

// Teams and team threads for the Star terminal (GenLabsAI/star#105).
// The teams dialog lists the account's teams and their projects. Picking
// a project lists that project's threads, and picking a thread opens it
// in the normal chat view.

import (
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/commands"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/x/ansi"

	uv "github.com/charmbracelet/ultraviolet"
)

const (
	// TeamsID is the identifier for the teams dialog.
	TeamsID = "teams"
	// TeamThreadsID is the identifier for a team project's threads.
	TeamThreadsID = "team-threads"
	// TeamInviteID is the identifier for the invite link dialog.
	TeamInviteID = "team-invite"
)

// TeamsDialogMaxHeight bounds the teams list.
const TeamsDialogMaxHeight = 16

// teamRow is one row: a team header, a project inside a team, or a
// non-selectable line for one team member. The role is kept apart so the
// row can shorten the email and still show the role in full.
type teamRow struct {
	teamID     string
	teamName   string
	projectKey string
	label      string
	role       string
	header     bool
	selectable bool
}

// Teams lists the account's teams and their projects.
type Teams struct {
	com      *common.Common
	help     help.Model
	rows     []teamRow
	selected int
	offset   int
	height   int

	keyMap struct {
		Next     key.Binding
		Previous key.Binding
		Select   key.Binding
		Invite   key.Binding
		Close    key.Binding
	}
}

var _ Dialog = (*Teams)(nil)

// NewTeams creates the teams dialog. Each team shows its full member
// list, then its projects.
func NewTeams(com *common.Common, teams []threads.Team, projects map[string][]threads.TeamProject, members map[string][]threads.TeamMember) *Teams {
	d := &Teams{com: com}
	d.help = help.New()
	d.help.Styles = com.Styles.DialogHelpStyles()
	d.keyMap.Next = key.NewBinding(key.WithKeys("down", "ctrl+n", "j"), key.WithHelp("↓", "next"))
	d.keyMap.Previous = key.NewBinding(key.WithKeys("up", "ctrl+p", "k"), key.WithHelp("↑", "previous"))
	d.keyMap.Select = key.NewBinding(key.WithKeys("enter", "tab"), key.WithHelp("enter", "open"))
	d.keyMap.Invite = key.NewBinding(key.WithKeys("i"), key.WithHelp("i", "invite"))
	d.keyMap.Close = CloseKey
	for _, team := range teams {
		name := strings.TrimSpace(team.Name)
		if name == "" {
			name = team.ID
		}
		role := ""
		if team.Role != "" {
			role = " (" + team.Role + ")"
		}
		teamProjects := projects[team.ID]
		headerLabel := name + role
		if len(teamProjects) == 0 {
			headerLabel += " · no projects"
		}
		d.rows = append(d.rows, teamRow{
			teamID:     team.ID,
			teamName:   name,
			label:      headerLabel,
			header:     true,
			selectable: true,
		})
		teamMembers := members[team.ID]
		if len(teamMembers) > 0 {
			d.rows = append(d.rows, teamRow{label: "  Members:"})
			for _, member := range teamMembers {
				email := strings.TrimSpace(member.Email)
				if email == "" {
					email = "(no email)"
				}
				d.rows = append(d.rows, teamRow{
					label: "    " + email,
					role:  strings.TrimSpace(member.Role),
				})
			}
		}
		for _, project := range teamProjects {
			key := strings.TrimSpace(project.ProjectKey)
			if key == "" {
				key = strings.TrimSpace(project.Name)
			}
			d.rows = append(d.rows, teamRow{
				teamID:     team.ID,
				teamName:   name,
				projectKey: key,
				label:      "  " + key,
				selectable: true,
			})
		}
	}
	d.selected = d.firstSelectable()
	return d
}

// firstSelectable returns the first row a user can act on, so the dialog
// opens with a live selection instead of a non-selectable team header.
func (d *Teams) firstSelectable() int {
	for i := range d.rows {
		if d.selectable(i) {
			return i
		}
	}
	return 0
}

// ID implements [Dialog].
func (*Teams) ID() string { return TeamsID }

func (d *Teams) selectable(index int) bool {
	return index >= 0 && index < len(d.rows) && d.rows[index].selectable
}

func (d *Teams) move(delta int) {
	next := d.selected + delta
	for next >= 0 && next < len(d.rows) {
		if d.selectable(next) {
			d.selected = next
			return
		}
		next += delta
	}
}

// HandleMsg implements [Dialog].
func (d *Teams) HandleMsg(msg tea.Msg) Action {
	if keyMsg, ok := msg.(tea.KeyPressMsg); ok {
		switch {
		case key.Matches(keyMsg, d.keyMap.Close):
			return ActionClose{}
		case key.Matches(keyMsg, d.keyMap.Next):
			d.move(1)
		case key.Matches(keyMsg, d.keyMap.Previous):
			d.move(-1)
		case key.Matches(keyMsg, d.keyMap.Select):
			if !d.selectable(d.selected) {
				return nil
			}
			row := d.rows[d.selected]
			return ActionOpenTeamProject{TeamID: row.teamID, TeamName: row.teamName, ProjectKey: row.projectKey}
		case key.Matches(keyMsg, d.keyMap.Invite):
			if !d.selectable(d.selected) {
				return nil
			}
			row := d.rows[d.selected]
			return ActionCreateTeamInvite{
				TeamID:   row.teamID,
				TeamName: row.teamName,
				Arguments: []commands.Argument{
					{ID: "email", Title: "Email", Description: "The invite works only for this email address", Required: true},
					{ID: "role", Title: "Role", Description: "member, admin or viewer (default member)"},
				},
			}
		}
	}
	return nil
}

// Draw implements [Dialog].
func (d *Teams) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := d.com.Styles
	width := max(0, min(defaultDialogMaxWidth, area.Dx()-t.Dialog.View.GetHorizontalBorderSize()))
	innerWidth := width - t.Dialog.View.GetHorizontalFrameSize()
	height := max(0, min(TeamsDialogMaxHeight, area.Dy()-t.Dialog.View.GetVerticalBorderSize()))
	d.height = max(1, height-3)
	d.scrollToSelection()

	var body strings.Builder
	if len(d.rows) == 0 {
		body.WriteString(t.Dialog.NormalItem.Render("No teams yet. Use /teams create <name> to make one."))
	} else {
		for i := d.offset; i < len(d.rows) && i < d.offset+d.height; i++ {
			body.WriteString(d.row(i, innerWidth))
			if i < len(d.rows)-1 && i < d.offset+d.height-1 {
				body.WriteString("\n")
			}
		}
	}
	rc := NewRenderContext(t, width)
	rc.Title = "Teams"
	rc.AddPart(t.Dialog.List.Render(body.String()))
	rc.Help = renderDialogHelp(t, &d.help, d, innerWidth)
	view := rc.Render()
	DrawCenter(scr, area, view, t.Background)
	return nil
}

func (d *Teams) row(index, width int) string {
	t := d.com.Styles
	row := d.rows[index]
	style := t.Dialog.NormalItem
	if row.header {
		style = t.Dialog.NormalItem
	} else if index == d.selected {
		style = t.Dialog.SelectedItem
	}
	// The item style adds padding on each side, so keep the text inside
	// the dialog content area to avoid a wrap onto the next line.
	contentWidth := max(0, width-style.GetHorizontalFrameSize())
	if row.role != "" {
		suffix := " · " + row.role
		if ansi.StringWidth(suffix) >= contentWidth {
			return style.Render(ansi.Truncate(row.role, contentWidth, "…"))
		}
		prefix := ansi.Truncate(row.label, contentWidth-ansi.StringWidth(suffix), "…")
		return style.Render(prefix + suffix)
	}
	return style.Render(ansi.Truncate(row.label, contentWidth, "…"))
}

func (d *Teams) scrollToSelection() {
	if d.selected < d.offset {
		d.offset = d.selected
	}
	if d.height > 0 && d.selected >= d.offset+d.height {
		d.offset = d.selected - d.height + 1
	}
}

// ShortHelp implements [help.KeyMap].
func (d *Teams) ShortHelp() []key.Binding {
	return []key.Binding{d.keyMap.Previous, d.keyMap.Next, d.keyMap.Select, d.keyMap.Invite, d.keyMap.Close}
}

// FullHelp implements [help.KeyMap].
func (d *Teams) FullHelp() [][]key.Binding {
	return [][]key.Binding{{d.keyMap.Previous, d.keyMap.Next, d.keyMap.Select, d.keyMap.Invite, d.keyMap.Close}}
}

// TeamThreads lists the threads in one team project.
type TeamThreads struct {
	com      *common.Common
	help     help.Model
	teamName string
	items    []threads.Thread
	selected int
	offset   int
	height   int

	keyMap struct {
		Next     key.Binding
		Previous key.Binding
		Select   key.Binding
		Close    key.Binding
	}
}

var _ Dialog = (*TeamThreads)(nil)

// NewTeamThreads creates the thread list for one team project.
func NewTeamThreads(com *common.Common, teamName string, items []threads.Thread) *TeamThreads {
	d := &TeamThreads{com: com, teamName: teamName, items: items}
	d.help = help.New()
	d.help.Styles = com.Styles.DialogHelpStyles()
	d.keyMap.Next = key.NewBinding(key.WithKeys("down", "ctrl+n", "j"), key.WithHelp("↓", "next"))
	d.keyMap.Previous = key.NewBinding(key.WithKeys("up", "ctrl+p", "k"), key.WithHelp("↑", "previous"))
	d.keyMap.Select = key.NewBinding(key.WithKeys("enter", "tab"), key.WithHelp("enter", "open"))
	d.keyMap.Close = CloseKey
	return d
}

// ID implements [Dialog].
func (*TeamThreads) ID() string { return TeamThreadsID }

// HandleMsg implements [Dialog].
func (d *TeamThreads) HandleMsg(msg tea.Msg) Action {
	if keyMsg, ok := msg.(tea.KeyPressMsg); ok {
		switch {
		case key.Matches(keyMsg, d.keyMap.Close):
			return ActionClose{}
		case key.Matches(keyMsg, d.keyMap.Next):
			if d.selected < len(d.items)-1 {
				d.selected++
			}
		case key.Matches(keyMsg, d.keyMap.Previous):
			if d.selected > 0 {
				d.selected--
			}
		case key.Matches(keyMsg, d.keyMap.Select):
			if len(d.items) == 0 {
				return nil
			}
			item := d.items[d.selected]
			title := strings.TrimSpace(item.Title)
			if title == "" {
				title = "Team thread"
			}
			return ActionOpenCloudWork{ThreadID: item.ID, Title: title, Team: d.teamName}
		}
	}
	return nil
}

// Draw implements [Dialog].
func (d *TeamThreads) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := d.com.Styles
	width := max(0, min(defaultDialogMaxWidth, area.Dx()-t.Dialog.View.GetHorizontalBorderSize()))
	innerWidth := width - t.Dialog.View.GetHorizontalFrameSize()
	height := max(0, min(TeamsDialogMaxHeight, area.Dy()-t.Dialog.View.GetVerticalBorderSize()))
	d.height = max(1, height-3)
	d.scrollToSelection()

	var body strings.Builder
	if len(d.items) == 0 {
		body.WriteString(t.Dialog.NormalItem.Render("No team threads in this project yet."))
	} else {
		for i := d.offset; i < len(d.items) && i < d.offset+d.height; i++ {
			item := d.items[i]
			title := strings.TrimSpace(item.Title)
			if title == "" {
				title = "Team thread"
			}
			marker := item.VisibilityLabel()
			if marker == "" {
				marker = "team-public"
			}
			title = "[" + marker + "] " + title
			info := item.State
			if item.Role != "" {
				info = item.Role
			}
			if info != "" {
				title += "  · " + info
			}
			style := t.Dialog.NormalItem
			if i == d.selected {
				style = t.Dialog.SelectedItem
			}
			body.WriteString(style.Render(ansi.Truncate(title, max(0, innerWidth), "…")))
			if i < len(d.items)-1 && i < d.offset+d.height-1 {
				body.WriteString("\n")
			}
		}
	}
	rc := NewRenderContext(t, width)
	rc.Title = "Team threads"
	if d.teamName != "" {
		rc.Title = "Team threads · " + d.teamName
	}
	rc.AddPart(t.Dialog.List.Render(body.String()))
	rc.Help = renderDialogHelp(t, &d.help, d, innerWidth)
	view := rc.Render()
	DrawCenter(scr, area, view, t.Background)
	return nil
}

func (d *TeamThreads) scrollToSelection() {
	if d.selected < d.offset {
		d.offset = d.selected
	}
	if d.height > 0 && d.selected >= d.offset+d.height {
		d.offset = d.selected - d.height + 1
	}
}

// ShortHelp implements [help.KeyMap].
func (d *TeamThreads) ShortHelp() []key.Binding {
	return []key.Binding{d.keyMap.Previous, d.keyMap.Next, d.keyMap.Select, d.keyMap.Close}
}

// FullHelp implements [help.KeyMap].
func (d *TeamThreads) FullHelp() [][]key.Binding {
	return [][]key.Binding{{d.keyMap.Previous, d.keyMap.Next, d.keyMap.Select, d.keyMap.Close}}
}

// TeamInvite shows a new invite link once, so it can be copied.
type TeamInvite struct {
	com    *common.Common
	help   help.Model
	link   string
	email  string
	keyMap struct {
		Close key.Binding
	}
}

var _ Dialog = (*TeamInvite)(nil)

// NewTeamInvite creates the invite link dialog for one email address.
func NewTeamInvite(com *common.Common, link, email string) *TeamInvite {
	d := &TeamInvite{com: com, link: link, email: email}
	d.help = help.New()
	d.help.Styles = com.Styles.DialogHelpStyles()
	d.keyMap.Close = CloseKey
	return d
}

// ID implements [Dialog].
func (*TeamInvite) ID() string { return TeamInviteID }

// HandleMsg implements [Dialog].
func (d *TeamInvite) HandleMsg(msg tea.Msg) Action {
	if keyMsg, ok := msg.(tea.KeyPressMsg); ok && key.Matches(keyMsg, d.keyMap.Close) {
		return ActionClose{}
	}
	return nil
}

// Draw implements [Dialog].
func (d *TeamInvite) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := d.com.Styles
	width := max(0, min(defaultDialogMaxWidth, area.Dx()-t.Dialog.View.GetHorizontalBorderSize()))
	innerWidth := width - t.Dialog.View.GetHorizontalFrameSize()
	noteText := "Share this link. It works once and can add only one new person."
	if strings.TrimSpace(d.email) != "" {
		noteText = "Share this link with " + strings.TrimSpace(d.email) + ". Only the signed-in account with that verified email can join. It works once."
	}
	note := t.Dialog.NormalItem.Render(ansi.Wrap(noteText, max(1, innerWidth), ""))
	// The selected style adds one cell of padding on each side, so keep
	// each piece two cells narrower than the dialog content.
	linkWidth := max(1, innerWidth-2)
	// A URL has no spaces to break on, so split it into fixed-width pieces
	// to show the whole one-time link inside the dialog.
	linkRunes := []rune(d.link)
	linkLines := make([]string, 0, (len(linkRunes)+linkWidth-1)/linkWidth)
	for len(linkRunes) > 0 {
		n := min(linkWidth, len(linkRunes))
		linkLines = append(linkLines, string(linkRunes[:n]))
		linkRunes = linkRunes[n:]
	}
	for i, line := range linkLines {
		linkLines[i] = t.Dialog.SelectedItem.Render(line)
	}
	body := note + "\n\n" + strings.Join(linkLines, "\n")
	rc := NewRenderContext(t, width)
	rc.Title = "Invite link"
	rc.AddPart(t.Dialog.List.Render(body))
	rc.Help = renderDialogHelp(t, &d.help, d, innerWidth)
	view := rc.Render()
	DrawCenter(scr, area, view, t.Background)
	return nil
}

// ShortHelp implements [help.KeyMap].
func (d *TeamInvite) ShortHelp() []key.Binding { return []key.Binding{d.keyMap.Close} }

// FullHelp implements [help.KeyMap].
func (d *TeamInvite) FullHelp() [][]key.Binding { return [][]key.Binding{{d.keyMap.Close}} }
