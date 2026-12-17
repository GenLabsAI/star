package chat

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/agent/tools"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/pubsub"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
)

// monitorOutputLines is how many lines of a watched command's output the
// transcript line shows once it exits.
const monitorOutputLines = 3

// MonitorStateItem is implemented by the monitor tool item, which the UI
// updates from monitor events so the line stays current while the command
// runs and after it exits.
type MonitorStateItem interface {
	SetMonitorState(ev pubsub.MonitorEvent) bool
}

// MonitorToolMessageItem is the monitor tool call in the transcript. It
// reads "Star is monitoring a command" while the command runs, and
// "Star watched a command" with the exit status once it exits, so the watch
// is Star's own status line instead of a dialog or a message in the user's
// voice.
type MonitorToolMessageItem struct {
	*baseToolMessageItem

	started    time.Time
	finished   time.Time
	done       bool
	exitStatus string
	output     string
}

var (
	_ ToolMessageItem  = (*MonitorToolMessageItem)(nil)
	_ MonitorStateItem = (*MonitorToolMessageItem)(nil)
)

// NewMonitorToolMessageItem creates the transcript item for a monitor call.
func NewMonitorToolMessageItem(
	sty *styles.Styles,
	toolCall message.ToolCall,
	result *message.ToolResult,
	canceled bool,
) ToolMessageItem {
	m := &MonitorToolMessageItem{started: time.Now()}
	m.baseToolMessageItem = newBaseToolMessageItem(sty, toolCall, result, &MonitorToolRenderContext{monitor: m}, canceled)
	return m
}

// SetMonitorState applies a monitor event and reports whether the item
// changed. Output that arrives after the exit is ignored.
func (m *MonitorToolMessageItem) SetMonitorState(ev pubsub.MonitorEvent) bool {
	changed := false
	if !ev.Started.IsZero() && !ev.Started.Equal(m.started) {
		m.started = ev.Started
		changed = true
	}
	if !m.done && ev.Output != "" && ev.Output != m.output {
		m.output = ev.Output
		changed = true
	}
	if ev.Done && !m.done {
		m.done = true
		m.finished = time.Now()
		m.exitStatus = ev.ExitStatus
		m.output = ev.Output
		changed = true
	}
	if !changed {
		return false
	}
	m.clearCache()
	m.Bump()
	return true
}

// Done reports whether the watched command has exited.
func (m *MonitorToolMessageItem) Done() bool { return m.done }

// ExitStatus is how the command ended, or "" when it finished cleanly or is
// still running.
func (m *MonitorToolMessageItem) ExitStatus() string { return m.exitStatus }

// Output is the tail of the command's output known so far.
func (m *MonitorToolMessageItem) Output() string { return m.output }

// elapsed is how long the watched command ran, or has run so far.
func (m *MonitorToolMessageItem) elapsed() time.Duration {
	end := m.finished
	if end.IsZero() {
		end = time.Now()
	}
	if m.started.IsZero() || end.Before(m.started) {
		return 0
	}
	return end.Sub(m.started)
}

// MonitorToolRenderContext renders the monitor tool item.
type MonitorToolRenderContext struct {
	monitor *MonitorToolMessageItem
}

// RenderTool implements the [ToolRenderer] interface.
func (r *MonitorToolRenderContext) RenderTool(sty *styles.Styles, width int, opts *ToolRenderOpts) string {
	cappedWidth := cappedMessageWidth(width)
	if opts.IsStreamingInput() || opts.IsPending() {
		return truncateToWidth(pendingTool(sty, "Monitor", opts.Anim, opts.Compact), cappedWidth)
	}

	var params tools.MonitorParams
	_ = json.Unmarshal([]byte(opts.ToolCall.Input), &params)

	m := r.monitor
	status := ToolStatusRunning
	headline := "Star is monitoring a command"
	state := "Running"
	if m.done {
		headline = "Star watched a command"
		status = ToolStatusSuccess
		state = "Finished after " + common.FormatDuration(m.elapsed())
		if m.exitStatus != "" {
			status = ToolStatusError
			state += " · " + m.exitStatus
		} else {
			state += " · finished cleanly"
		}
	}

	header := fmt.Sprintf("%s %s", toolIcon(sty, status), sty.Tool.NameNormal.Render(headline))
	if opts.Compact {
		return truncateToWidth(header, cappedWidth)
	}

	lines := []string{header}
	if params.Command != "" {
		lines = append(lines, "", "  "+sty.Tool.Description.Render("$ "+monitorFirstLine(params.Command, cappedWidth-4)))
	}
	lines = append(lines, "  "+sty.Tool.ParamMain.Render(state))
	if m.done && m.output != "" {
		for _, line := range strings.Split(lastLines(ansi.Strip(m.output), monitorOutputLines), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			lines = append(lines, "  "+sty.Tool.Body.Render(truncateToWidth(line, 100)))
		}
	}
	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}

// monitorFirstLine returns the first non-empty line of s, shortened to max
// cells.
func monitorFirstLine(s string, max int) string {
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		return truncateToWidth(line, max)
	}
	return ""
}
