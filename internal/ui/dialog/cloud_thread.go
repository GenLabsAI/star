package dialog

import (
	"context"
	"image"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// CloudThreadID is the identifier for the read-only cloud thread dialog.
const CloudThreadID = "cloud-thread"

// CloudThreadReader is implemented by workspaces that can read a cloud thread
// with the signed-in account's credential.
type CloudThreadReader interface {
	ReadCloudThread(ctx context.Context, threadID string) (cloud.ThreadTranscript, error)
}

// cloudThreadLoadedMsg carries the result of reading a cloud thread off the
// Update goroutine.
type cloudThreadLoadedMsg struct {
	threadID   string
	transcript cloud.ThreadTranscript
	err        error
}

// CloudThread shows one cloud session read-only: a search hit that is not in
// the local database. The terminal does not continue it; the cloud side owns
// it.
type CloudThread struct {
	com  *common.Common
	help help.Model

	threadID string
	title    string
	meta     string

	transcript cloud.ThreadTranscript
	loaded     bool
	errText    string
	offset     int
	bodyArea   image.Rectangle

	keyMap struct {
		Close key.Binding
		Up    key.Binding
		Down  key.Binding
		Page  key.Binding
	}
}

var _ Dialog = (*CloudThread)(nil)

// NewCloudThread builds the read-only viewer for one cloud search hit.
func NewCloudThread(com *common.Common, hit ActionSearchJumpToMessage) *CloudThread {
	meta := make([]string, 0, 2)
	if hit.Project != "" {
		meta = append(meta, hit.Project)
	}
	if hit.Time > 0 {
		meta = append(meta, compactAgo(hit.Time))
	}
	c := &CloudThread{
		com:      com,
		threadID: hit.SessionID,
		title:    hit.Title,
		meta:     strings.Join(meta, " · "),
	}
	helpModel := help.New()
	helpModel.Styles = com.Styles.DialogHelpStyles()
	c.help = helpModel
	c.keyMap.Close = CloseKey
	c.keyMap.Up = key.NewBinding(key.WithKeys("up", "ctrl+p"), key.WithHelp("↑", "scroll"))
	c.keyMap.Down = key.NewBinding(key.WithKeys("down", "ctrl+n"), key.WithHelp("↓", "scroll"))
	c.keyMap.Page = key.NewBinding(key.WithKeys("pgup", "pgdown", " ", "b", "f"), key.WithHelp("space", "page"))
	return c
}

// ID implements Dialog.
func (c *CloudThread) ID() string { return CloudThreadID }

// ShortHelp implements help.KeyMap.
func (c *CloudThread) ShortHelp() []key.Binding {
	return []key.Binding{c.keyMap.Up, c.keyMap.Page, c.keyMap.Close}
}

// FullHelp implements help.KeyMap.
func (c *CloudThread) FullHelp() [][]key.Binding {
	return [][]key.Binding{c.ShortHelp()}
}

// LoadCmd reads the cloud thread off the Update goroutine.
func (c *CloudThread) LoadCmd(reader CloudThreadReader) tea.Cmd {
	threadID := c.threadID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		transcript, err := reader.ReadCloudThread(ctx, threadID)
		return cloudThreadLoadedMsg{threadID: threadID, transcript: transcript, err: err}
	}
}

// HandleMsg implements Dialog.
func (c *CloudThread) HandleMsg(msg tea.Msg) Action {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch {
		case key.Matches(msg, c.keyMap.Close):
			return ActionClose{}
		case key.Matches(msg, c.keyMap.Up):
			if c.offset > 0 {
				c.offset--
			}
		case key.Matches(msg, c.keyMap.Down):
			c.offset++
		case key.Matches(msg, c.keyMap.Page):
			switch msg.String() {
			case "pgup", "b":
				c.offset = max(0, c.offset-10)
			default:
				c.offset += 10
			}
		}
	case cloudThreadLoadedMsg:
		if msg.threadID != c.threadID {
			return nil
		}
		c.loaded = true
		if msg.err != nil {
			c.errText = msg.err.Error()
			return nil
		}
		c.transcript = msg.transcript
		if c.title == "" {
			c.title = msg.transcript.Title
		}
	}
	return nil
}

// Draw implements Dialog.
func (c *CloudThread) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := c.com.Styles
	c.bodyArea = area
	width := max(0, min(defaultDialogMaxWidth+40, area.Dx()-4))
	height := max(0, min(defaultDialogHeight+14, area.Dy()-4))
	innerWidth := width - t.Dialog.View.GetHorizontalFrameSize()
	textWidth := max(10, innerWidth-t.Dialog.NormalItem.GetHorizontalFrameSize()-2)

	rc := NewRenderContext(t, width)
	rc.Title = "Cloud session (read-only)"

	title := c.title
	if title == "" {
		title = "(untitled cloud thread)"
	}
	rc.AddPart(t.Dialog.NormalItem.Render(ansi.Truncate(title, textWidth, "…")))
	if c.meta != "" {
		rc.AddPart(t.Dialog.NormalItem.Render(ansi.Truncate(c.meta, textWidth, "…")))
	}
	rc.AddPart(t.Dialog.NormalItem.Render(ansi.Truncate("This thread is in the cloud. It opens here read-only.", textWidth, "…")))
	rc.AddPart(" ")

	// Leave room for the title bar, the header lines and the help line, then
	// show a window of the rendered transcript.
	maxLines := max(3, height-9)
	lines := c.renderedLines(t, textWidth)
	if c.loaded && c.errText == "" && len(lines) == 0 {
		lines = []string{"This cloud thread has no text to show."}
	}
	if len(lines) > 0 {
		maxOffset := max(0, len(lines)-maxLines)
		if c.offset > maxOffset {
			c.offset = maxOffset
		}
		if c.offset < 0 {
			c.offset = 0
		}
		end := min(len(lines), c.offset+maxLines)
		rc.AddPart(strings.Join(lines[c.offset:end], "\n"))
	}

	rc.Help = renderDialogHelp(t, &c.help, c, innerWidth)
	view := rc.Render()
	DrawCenterCursor(scr, area, view, nil, t.Background)
	return nil
}

// renderedLines wraps the cloud transcript into styled dialog lines.
func (c *CloudThread) renderedLines(t *styles.Styles, width int) []string {
	if !c.loaded && c.errText == "" {
		return []string{t.Dialog.NormalItem.Render("Reading the cloud session…")}
	}
	if c.errText != "" {
		wrapped := ansi.Wrap("Could not read the cloud session: "+c.errText, max(10, width), "")
		lines := strings.Split(wrapped, "\n")
		for index := range lines {
			lines[index] = t.Dialog.NormalItem.Render(lines[index])
		}
		return lines
	}
	var out []string
	roleStyle := t.Dialog.Sessions.InfoBlurred
	bodyStyle := t.Dialog.NormalItem
	for _, line := range c.transcript.Lines {
		role := strings.TrimSpace(line.Role)
		if role == "" {
			role = "message"
		}
		out = append(out, bodyStyle.Render(roleStyle.Render(role+":")))
		wrapped := ansi.Wrap(strings.TrimSpace(line.Text), max(10, width), "")
		for _, row := range strings.Split(wrapped, "\n") {
			out = append(out, bodyStyle.Render("  "+row))
		}
		out = append(out, "")
	}
	return out
}
