package dialog

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/memory"
	"github.com/charmbracelet/crush/internal/ui/common"
	uv "github.com/charmbracelet/ultraviolet"
)

// MemoryID is the identifier for the memory dialog.
const MemoryID = "memory"

// memoryVisibleRows caps the dialog's list so a large memory store cannot
// grow it past the screen.
const memoryVisibleRows = 12

// Memory notes are prose, not key-value rows, so the dialog is not held to
// the narrow dialog default: at 80 columns it uses what fits, and on a wide
// terminal it takes most of the width instead of wrapping a sentence every
// 66 cells.
const (
	memoryDialogMinWidth = 46
	memoryDialogMaxWidth = 160
	memoryDialogMargin   = 8
)

func memoryDialogWidth(areaWidth, frame int) int {
	return max(memoryDialogMinWidth, min(memoryDialogMaxWidth, areaWidth-frame-memoryDialogMargin))
}

// Memory shows what the agent remembers: the durable notes it kept from
// earlier sessions, in both scopes. Enter opens one in full, d forgets it.
// Editing is deliberately not here: a note is a file, and the agent that
// wrote it is the thing to ask.
type Memory struct {
	com    *common.Common
	stores *memory.Stores
	items  []memory.Item

	cursor int
	offset int

	detail     bool
	body       []string
	bodyOffset int

	status string

	width  int
	help   help.Model
	keyMap struct {
		Up     key.Binding
		Down   key.Binding
		View   key.Binding
		Forget key.Binding
		Back   key.Binding
		Close  key.Binding
	}
}

var _ Dialog = (*Memory)(nil)

// NewMemory creates the dialog over the workspace's stores.
func NewMemory(com *common.Common) *Memory {
	m := &Memory{com: com}
	m.help = help.New()
	m.help.Styles = com.Styles.DialogHelpStyles()

	m.keyMap.Up = key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up"))
	m.keyMap.Down = key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down"))
	m.keyMap.View = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "read"))
	m.keyMap.Forget = key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "forget"))
	m.keyMap.Back = key.NewBinding(key.WithKeys("esc", "backspace"), key.WithHelp("esc", "back"))
	m.keyMap.Close = CloseKey

	m.reload()
	return m
}

// ID implements Dialog.
func (m *Memory) ID() string { return MemoryID }

// Items returns the entries currently listed, for tests.
func (m *Memory) Items() []memory.Item { return m.items }

// AccountStatus returns the account-sync line shown in the dialog.
func (m *Memory) AccountStatus() string {
	if m.stores == nil {
		return ""
	}
	return m.stores.AccountStatus()
}

func (m *Memory) accountStatus() string {
	if m.detail {
		return ""
	}
	return m.AccountStatus()
}

// Status returns the last action's message, for tests.
func (m *Memory) Status() string { return m.status }

// reload reads both scopes from disk. A read failure is shown in the
// dialog rather than dropped, because a memory the user cannot see is
// worse than one they cannot read.
func (m *Memory) reload() {
	m.stores = memory.NewStores(m.com.Workspace.WorkingDir(), m.com.Config().Options.DataDirectory)
	items, err := m.stores.List()
	if err != nil {
		m.status = err.Error()
		m.items = nil
		return
	}
	m.items = items
	m.cursor = min(m.cursor, max(0, len(items)-1))
}

// HandleMsg implements Dialog.
func (m *Memory) HandleMsg(msg tea.Msg) Action {
	press, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}
	if m.detail {
		switch {
		case key.Matches(press, m.keyMap.Up):
			m.bodyOffset = max(0, m.bodyOffset-1)
		case key.Matches(press, m.keyMap.Down):
			m.bodyOffset = min(max(0, len(m.body)-memoryVisibleRows), m.bodyOffset+1)
		case key.Matches(press, m.keyMap.Back):
			m.detail = false
			m.bodyOffset = 0
		case key.Matches(press, m.keyMap.Close):
			return ActionClose{}
		}
		return nil
	}

	switch {
	case key.Matches(press, m.keyMap.Up):
		m.cursor = max(0, m.cursor-1)
		m.offset = memoryOffset(m.cursor, m.offset, len(m.items))
	case key.Matches(press, m.keyMap.Down):
		m.cursor = min(len(m.items)-1, m.cursor+1)
		m.offset = memoryOffset(m.cursor, m.offset, len(m.items))
	case key.Matches(press, m.keyMap.View):
		if m.cursor < 0 || m.cursor >= len(m.items) {
			return nil
		}
		item := m.items[m.cursor]
		_, body, err := m.stores.Get(item.Scope, item.Name)
		if err != nil {
			m.status = err.Error()
			return nil
		}
		m.body = strings.Split(strings.TrimRight(body, "\n"), "\n")
		m.bodyOffset = 0
		m.detail = true
		m.reload()
	case key.Matches(press, m.keyMap.Forget):
		if m.cursor < 0 || m.cursor >= len(m.items) {
			return nil
		}
		item := m.items[m.cursor]
		if err := m.stores.Forget(item.Scope, item.Name); err != nil {
			m.status = err.Error()
			return nil
		}
		m.status = "Forgot " + item.Name
		m.reload()
	case key.Matches(press, m.keyMap.Close):
		return ActionClose{}
	}
	return nil
}

// Draw implements Dialog.
func (m *Memory) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := m.com.Styles
	m.width = memoryDialogWidth(area.Dx(), t.Dialog.View.GetHorizontalFrameSize())
	DrawCenter(scr, area, m.dialogContent(), t.Background)
	return nil
}

func (m *Memory) dialogContent() string {
	t := m.com.Styles
	innerWidth := m.width - t.Dialog.View.GetHorizontalFrameSize()
	rc := NewRenderContext(t, m.width)
	rc.Title = "Memory"
	if m.detail && m.cursor < len(m.items) {
		rc.TitleInfo = t.Dialog.SecondaryText.Render(memoryScopeLabel(m.items[m.cursor]))
	}
	rc.AddPart(m.innerContent(innerWidth))
	if account := m.accountStatus(); account != "" {
		rc.AddPart(t.Dialog.SecondaryText.Width(innerWidth).Padding(0, 1).Render(account))
	}
	if m.status != "" {
		rc.AddPart(t.Dialog.SecondaryText.Width(innerWidth).Padding(0, 1).Render(m.status))
	}
	rc.Help = renderDialogHelp(t, &m.help, m, innerWidth)
	return rc.Render()
}

func (m *Memory) innerContent(innerWidth int) string {
	t := m.com.Styles
	if m.detail {
		return m.bodyView(innerWidth)
	}
	if len(m.items) == 0 {
		return t.Dialog.SecondaryText.
			Width(innerWidth).
			Padding(0, 1).
			Render("Nothing remembered yet. The agent saves a note when it learns something worth keeping, and you can ask it to save one.")
	}

	visible := min(memoryVisibleRows, len(m.items))
	first := memoryOffset(m.cursor, m.offset, len(m.items))
	last := min(len(m.items), first+visible)
	rows := make([]string, 0, visible)
	for i := first; i < last; i++ {
		item := m.items[i]
		tag := "[repo]"
		if item.Scope == memory.ScopeGlobal {
			tag = "[global]"
		}
		if item.Superseded {
			tag = "[superseded]"
		}
		line := tag + " " + item.Name + "  " + item.Summary
		if i == m.cursor {
			rows = append(rows, t.Dialog.SelectedItem.Render(truncateToWidth(line, innerWidth-2)))
			continue
		}
		rows = append(rows, t.Dialog.NormalItem.Render(truncateToWidth(line, innerWidth-2)))
	}
	return strings.Join(rows, "\n")
}

// bodyView renders the open note, windowed so a long note scrolls
// instead of growing the dialog.
func (m *Memory) bodyView(innerWidth int) string {
	t := m.com.Styles
	text := t.Dialog.SecondaryText.
		Width(max(1, innerWidth-2)).
		Padding(0, 1).
		Render(strings.Join(m.body, "\n"))
	lines := strings.Split(text, "\n")
	visible := min(memoryVisibleRows, len(lines))
	start := max(0, min(m.bodyOffset, len(lines)-visible))
	return strings.Join(lines[start:start+visible], "\n")
}

// ShortHelp implements [help.KeyMap].
func (m *Memory) ShortHelp() []key.Binding {
	if m.detail {
		return []key.Binding{m.keyMap.Up, m.keyMap.Down, m.keyMap.Back, m.keyMap.Close}
	}
	return []key.Binding{m.keyMap.Up, m.keyMap.Down, m.keyMap.View, m.keyMap.Forget, m.keyMap.Close}
}

// FullHelp implements [help.KeyMap].
func (m *Memory) FullHelp() [][]key.Binding {
	return [][]key.Binding{m.ShortHelp()}
}

// memoryOffset keeps the cursor inside the visible window.
func memoryOffset(cursor, offset, total int) int {
	visible := min(memoryVisibleRows, total)
	if cursor < offset {
		return cursor
	}
	if cursor >= offset+visible {
		return cursor - visible + 1
	}
	return max(0, min(offset, max(0, total-visible)))
}

// truncateToWidth shortens a line to fit, so a long summary never wraps
// into a second row and breaks the selection highlight.
func truncateToWidth(line string, width int) string {
	if width <= 0 {
		return ""
	}
	runes := []rune(line)
	if len(runes) <= width {
		return line
	}
	if width <= 3 {
		return string(runes[:width])
	}
	return string(runes[:width-3]) + "..."
}

// memoryScopeLabel renders an entry's name, scope and date for the detail
// header, so a note can be recognised before it is trusted.
func memoryScopeLabel(item memory.Item) string {
	return fmt.Sprintf("%s [%s], updated %s", item.Name, item.Scope, item.Updated.Format("2006-01-02"))
}
