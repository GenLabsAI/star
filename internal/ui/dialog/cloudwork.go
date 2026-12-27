package dialog

// Cloud Work lists the runs the account owns, so a reopened app can show
// what the cloud did while it was closed (GenLabsAI/star#42).
//
// Each row is one cloud run: its title, its state (running, waiting,
// finished, failed, stopped) and when it last did something. Choosing a
// row opens that turn's transcript.

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/x/ansi"

	uv "github.com/charmbracelet/ultraviolet"
)

// CloudWorkID is the identifier for the cloud work dialog.
const CloudWorkID = "cloud-work"

// CloudWorkDialogMaxHeight bounds the list so a long history stays a
// window, not a full screen.
const CloudWorkDialogMaxHeight = 16

// CloudWork is the account's list of cloud runs.
type CloudWork struct {
	com      *common.Common
	help     help.Model
	items    []threads.Work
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

var _ Dialog = (*CloudWork)(nil)

// NewCloudWork creates the list. The items are already ordered by the
// caller; newest activity first is the useful order.
func NewCloudWork(com *common.Common, items []threads.Work) *CloudWork {
	work := &CloudWork{com: com, items: items}
	work.help = help.New()
	work.help.Styles = com.Styles.DialogHelpStyles()
	work.keyMap.Next = key.NewBinding(
		key.WithKeys("down", "ctrl+n", "j"),
		key.WithHelp("↓", "next"),
	)
	work.keyMap.Previous = key.NewBinding(
		key.WithKeys("up", "ctrl+p", "k"),
		key.WithHelp("↑", "previous"),
	)
	work.keyMap.Select = key.NewBinding(
		key.WithKeys("enter", "tab"),
		key.WithHelp("enter", "open"),
	)
	work.keyMap.Close = CloseKey
	return work
}

// ID implements [Dialog].
func (*CloudWork) ID() string { return CloudWorkID }

// HandleMsg implements [Dialog].
func (c *CloudWork) HandleMsg(msg tea.Msg) Action {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch {
		case key.Matches(msg, c.keyMap.Close):
			return ActionClose{}
		case key.Matches(msg, c.keyMap.Next):
			if c.selected < len(c.items)-1 {
				c.selected++
			}
		case key.Matches(msg, c.keyMap.Previous):
			if c.selected > 0 {
				c.selected--
			}
		case key.Matches(msg, c.keyMap.Select):
			if len(c.items) == 0 {
				return nil
			}
			item := c.items[c.selected]
			return ActionOpenCloudWork{ThreadID: item.ThreadID, Title: item.Title, Team: item.TeamName}
		}
	}
	return nil
}

// Draw implements [Dialog].
func (c *CloudWork) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := c.com.Styles
	width := max(0, min(defaultDialogMaxWidth, area.Dx()-t.Dialog.View.GetHorizontalBorderSize()))
	innerWidth := width - t.Dialog.View.GetHorizontalFrameSize()

	height := max(0, min(CloudWorkDialogMaxHeight, area.Dy()-t.Dialog.View.GetVerticalBorderSize()))
	c.height = max(1, height-3)
	c.scrollToSelection()

	var body strings.Builder
	if len(c.items) == 0 {
		body.WriteString(t.Dialog.NormalItem.Render("No cloud work yet. Turn cloud mode on with /cloud, then send a prompt."))
	} else {
		for i := c.offset; i < len(c.items) && i < c.offset+c.height; i++ {
			body.WriteString(c.row(i, innerWidth))
			if i < len(c.items)-1 && i < c.offset+c.height-1 {
				body.WriteString("\n")
			}
		}
	}

	rc := NewRenderContext(t, width)
	rc.Title = "Cloud work"
	rc.AddPart(t.Dialog.List.Render(body.String()))
	rc.Help = renderDialogHelp(t, &c.help, c, innerWidth)
	view := rc.Render()
	DrawCenter(scr, area, view, t.Background)
	return nil
}

// row renders one run: its title on the left and its state and last
// activity on the right.
func (c *CloudWork) row(index, width int) string {
	t := c.com.Styles
	item := c.items[index]
	info := item.StateLabel()
	if at := item.LastActiveTime(); !at.IsZero() {
		info += " · " + relativeActivity(at)
	}
	title := strings.TrimSpace(item.Title)
	if title == "" {
		title = "Cloud turn"
	}
	if item.TeamName != "" {
		label := "team-public"
		switch strings.ToLower(strings.TrimSpace(item.Visibility)) {
		case "private":
			label = "private"
		case "public", "team-public":
			label = "team-public"
		}
		title = "[" + item.TeamName + " · " + label + "] " + title
	}
	style := t.Dialog.NormalItem
	if index == c.selected {
		style = t.Dialog.SelectedItem
	}
	titleWidth := max(0, width-lipgloss.Width(info)-2)
	left := ansi.Truncate(title, titleWidth, "…")
	gap := max(1, width-lipgloss.Width(left)-lipgloss.Width(info)-2)
	return style.Render(left + strings.Repeat(" ", gap) + info)
}

func (c *CloudWork) scrollToSelection() {
	if c.selected < c.offset {
		c.offset = c.selected
	}
	if c.height > 0 && c.selected >= c.offset+c.height {
		c.offset = c.selected - c.height + 1
	}
}

// ShortHelp implements [help.KeyMap].
func (c *CloudWork) ShortHelp() []key.Binding {
	return []key.Binding{c.keyMap.Previous, c.keyMap.Next, c.keyMap.Select, c.keyMap.Close}
}

// FullHelp implements [help.KeyMap].
func (c *CloudWork) FullHelp() [][]key.Binding {
	return [][]key.Binding{{c.keyMap.Previous, c.keyMap.Next, c.keyMap.Select, c.keyMap.Close}}
}

// SortCloudWork orders runs by last activity, newest first, so the list
// opens on what is happening now.
func SortCloudWork(items []threads.Work) {
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].LastActiveTime().After(items[j].LastActiveTime())
	})
}

// relativeActivity is how long ago a run last did something, in words.
func relativeActivity(at time.Time) string {
	d := time.Since(at)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return at.Format("Jan 2")
	}
}
