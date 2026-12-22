package dialog

// Team threads for the Star terminal (GenLabsAI/star#105).
// All team management happens on the website. The terminal only lists
// the account's team threads, with the team name on each, and opens the
// chosen thread in the normal chat view.

import (
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/x/ansi"

	uv "github.com/charmbracelet/ultraviolet"
)

const (
	// TeamThreadsID is the identifier for the team thread list.
	TeamThreadsID = "team-threads"
)

// TeamsDialogMaxHeight bounds the team thread list.
const TeamsDialogMaxHeight = 16

// TeamThreadItem is one team thread row in the list.
type TeamThreadItem struct {
	Thread threads.Thread
	Team   string
}

// TeamThreads lists the account's team threads.
type TeamThreads struct {
	com      *common.Common
	help     help.Model
	items    []TeamThreadItem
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

// NewTeamThreads creates the thread list for the account's team threads.
func NewTeamThreads(com *common.Common, items []TeamThreadItem) *TeamThreads {
	d := &TeamThreads{com: com, items: items}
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
			title := strings.TrimSpace(item.Thread.Title)
			if title == "" {
				title = "Team thread"
			}
			team := strings.TrimSpace(item.Team)
			if team == "" {
				team = strings.TrimSpace(item.Thread.TeamName)
			}
			return ActionOpenCloudWork{ThreadID: item.Thread.ID, Title: title, Team: team}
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
		body.WriteString(t.Dialog.NormalItem.Render("No team threads yet. Manage teams on genlabs.dev/star."))
	} else {
		for i := d.offset; i < len(d.items) && i < d.offset+d.height; i++ {
			body.WriteString(d.row(i, innerWidth))
			if i < len(d.items)-1 && i < d.offset+d.height-1 {
				body.WriteString("\n")
			}
		}
	}
	rc := NewRenderContext(t, width)
	rc.Title = "Team threads"
	rc.AddPart(t.Dialog.List.Render(body.String()))
	rc.Help = renderDialogHelp(t, &d.help, d, innerWidth)
	view := rc.Render()
	DrawCenter(scr, area, view)
	return nil
}

func (d *TeamThreads) row(index, width int) string {
	t := d.com.Styles
	item := d.items[index]
	title := strings.TrimSpace(item.Thread.Title)
	if title == "" {
		title = "Team thread"
	}
	marker := item.Thread.VisibilityLabel()
	if marker == "" {
		marker = "team-public"
	}
	line := "[" + marker + "] " + title
	if team := strings.TrimSpace(item.Team); team != "" {
		line += "  · " + team
	} else if team := strings.TrimSpace(item.Thread.TeamName); team != "" {
		line += "  · " + team
	}
	info := item.Thread.State
	if item.Thread.Role != "" {
		info = item.Thread.Role
	}
	if info != "" {
		line += "  · " + info
	}
	style := t.Dialog.NormalItem
	if index == d.selected {
		style = t.Dialog.SelectedItem
	}
	return style.Render(ansi.Truncate(line, max(0, width), "…"))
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
