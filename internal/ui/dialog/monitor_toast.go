package dialog

import (
	"image"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/ui/common"
	uv "github.com/charmbracelet/ultraviolet"
)

// MonitorToastID is the identifier for the monitor toast.
const MonitorToastID = "monitor-toast"

// monitorOutputLines is how many lines of a watched command's output the
// toast shows.
const monitorOutputLines = 3

// MonitorToast is a small toast showing that Star is watching a command: what
// it runs, how long it has run, and how it exited. It reads as Star doing
// something, not as a message from the user or the model.
//
// The toast does not take the keyboard: typing keeps going to the composer
// while a command is being watched, so the user can ask the agent something
// in the meantime.
type MonitorToast struct {
	com        *common.Common
	SessionID  string
	MonitorID  string
	Command    string
	Started    time.Time
	Done       bool
	ExitStatus string
	Output     string
	compositor *lipgloss.Compositor
	keyMap     struct {
		Close key.Binding
	}
}

var (
	_ Dialog         = (*MonitorToast)(nil)
	_ KeyPassThrough = (*MonitorToast)(nil)
)

// NewMonitorToast creates a toast for a monitor event.
func NewMonitorToast(com *common.Common, ev pubsub.MonitorEvent) *MonitorToast {
	m := &MonitorToast{com: com}
	// Only esc: a plain letter binding would eat that letter while the user
	// types into the composer behind the toast.
	m.keyMap.Close = key.NewBinding(
		key.WithKeys("esc", "alt+esc"),
		key.WithHelp("esc", "hide"),
	)
	m.Apply(ev)
	return m
}

// Apply updates the toast from a monitor event.
func (m *MonitorToast) Apply(ev pubsub.MonitorEvent) {
	if ev.SessionID != "" {
		m.SessionID = ev.SessionID
	}
	if ev.MonitorID != "" {
		m.MonitorID = ev.MonitorID
	}
	if ev.Command != "" {
		m.Command = ev.Command
	}
	if !ev.Started.IsZero() {
		m.Started = ev.Started
	}
	if ev.Output != "" {
		m.Output = ev.Output
	}
	if ev.Done {
		m.Done = true
		m.ExitStatus = ev.ExitStatus
	}
}

// ID implements [Dialog].
func (*MonitorToast) ID() string {
	return MonitorToastID
}

// PassThroughKeys implements [KeyPassThrough]: the composer stays usable
// while Star watches a command.
func (*MonitorToast) PassThroughKeys() bool {
	return true
}

// HandleMsg implements [Dialog].
func (m *MonitorToast) HandleMsg(msg tea.Msg) Action {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if key.Matches(msg, m.keyMap.Close) {
			return ActionClose{}
		}
	case tea.MouseClickMsg:
		if common.HitButtonIndex(m.compositor, msg.X, msg.Y) == 0 {
			return ActionClose{}
		}
	}
	return nil
}

// Draw implements [Dialog].
func (m *MonitorToast) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	var (
		baseStyle = m.com.Styles.Dialog.Quit.Content
		hintStyle = m.com.Styles.Dialog.Quit.Hint
	)

	elapsed := common.FormatDuration(time.Since(m.Started))
	headline := "Star is monitoring a command"
	status := "Running for " + elapsed
	if m.Done {
		headline = "Star watched a command"
		status = "Finished after " + elapsed
		if m.ExitStatus != "" {
			status += " · " + m.ExitStatus
		} else {
			status += " · finished cleanly"
		}
	}

	lines := []string{
		baseStyle.Render(headline),
		hintStyle.Render("$ " + firstLine(m.Command, 62)),
		hintStyle.Render(status),
	}
	if m.Done && m.Output != "" {
		for _, line := range lastLines(m.Output, monitorOutputLines) {
			lines = append(lines, hintStyle.Render("  "+line))
		}
	}
	lines = append(lines, "", common.ButtonGroup(m.com.Styles, []common.ButtonOpts{
		{Text: "Hide", Selected: true, Padding: 3},
	}, " "))

	content := baseStyle.Render(lipgloss.JoinVertical(lipgloss.Left, lines...))
	frameStyle := m.com.Styles.Dialog.Quit.Frame
	view := frameStyle.Render(content)

	width, height := lipgloss.Size(view)
	width = min(width, area.Dx())
	height = min(height, area.Dy())
	bottomRight := image.Rect(area.Max.X-width, area.Max.Y-height, area.Max.X, area.Max.Y)

	frameTop := bottomRight.Min.Y + frameStyle.GetBorderTopSize() + frameStyle.GetPaddingTop()
	contentLeft := bottomRight.Min.X + frameStyle.GetBorderLeftSize() + frameStyle.GetPaddingLeft()
	buttonWidth := lipgloss.Width(lines[len(lines)-1])
	buttonX := contentLeft + max(0, (lipgloss.Width(content)-buttonWidth)/2)
	buttonY := frameTop + len(lines) - 1
	m.compositor = common.ButtonHitCompositor(m.com.Styles, []common.ButtonOpts{
		{Text: "Hide", Selected: true, Padding: 3},
	}, " ", buttonX, buttonY)

	uv.NewStyledString(view).Draw(scr, bottomRight)
	return nil
}

// ShortHelp implements [help.KeyMap].
func (m *MonitorToast) ShortHelp() []key.Binding {
	return []key.Binding{m.keyMap.Close}
}

// FullHelp implements [help.KeyMap].
func (m *MonitorToast) FullHelp() [][]key.Binding {
	return [][]key.Binding{{m.keyMap.Close}}
}

// firstLine returns the first non-empty line of s, shortened to max cells.
func firstLine(s string, max int) string {
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if lipgloss.Width(line) > max {
			return truncate(line, max)
		}
		return line
	}
	return ""
}

// lastLines returns the last n non-empty, trimmed lines of s.
func lastLines(s string, n int) []string {
	var lines []string
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lines = append(lines, truncate(line, 66))
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// truncate shortens s to at most max cells, ending in an ellipsis.
func truncate(s string, max int) string {
	if lipgloss.Width(s) <= max {
		return s
	}
	runes := []rune(s)
	if len(runes) > max-1 {
		runes = runes[:max-1]
	}
	return string(runes) + "…"
}
