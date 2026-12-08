package model

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/preview"
	"github.com/charmbracelet/crush/internal/ui/chat"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// previewPollInterval is how often the TUI asks the edge what the cloud
// environment is publishing. The environment publishes by itself, so the
// UI only has to notice new URLs; there is nothing to start from here.
const previewPollInterval = 4 * time.Second

// previewRegistry tracks what the edge last reported per session.
type previewRegistry = preview.Registry

// previewSource is the workspace capability behind previews. AppWorkspace
// implements it; client/server mode does not, so the TUI probes with a
// type assertion like it does for cloud turns.
type previewSource interface {
	AgentPreviews(ctx context.Context, sessionID string) ([]preview.Preview, error)
	AgentRevokePreviews(ctx context.Context, sessionID string) error
}

type previewPollMsg struct {
	sessionID string
}

type previewListMsg struct {
	sessionID string
	previews  []preview.Preview
	err       error
}

type previewRevokedMsg struct {
	sessionID string
	err       error
}

func (m *UI) previewSourceFor() previewSource {
	if m.com == nil || m.com.Workspace == nil {
		return nil
	}
	src, _ := m.com.Workspace.(previewSource)
	return src
}

// startPreviewWatch begins polling for the current session. It is called
// when cloud mode turns on and keeps re-arming itself while it is on.
func (m *UI) startPreviewWatch() tea.Cmd {
	if !m.cloudModeFor(m.currentSessionID()) {
		return nil
	}
	return m.pollPreviews()
}

func (m *UI) pollPreviews() tea.Cmd {
	sessionID := m.currentSessionID()
	if sessionID == "" {
		return nil
	}
	return tea.Tick(previewPollInterval, func(time.Time) tea.Msg {
		return previewPollMsg{sessionID: sessionID}
	})
}

func (m *UI) fetchPreviews(sessionID string) tea.Cmd {
	src := m.previewSourceFor()
	if src == nil {
		return nil
	}
	return func() tea.Msg {
		list, err := src.AgentPreviews(context.Background(), sessionID)
		return previewListMsg{sessionID: sessionID, previews: list, err: err}
	}
}

// handlePreviewPoll asks the edge and re-arms the next poll. A failed
// poll is silent: the next tick retries, and a transient edge error must
// not fill the transcript.
func (m *UI) handlePreviewPoll(msg previewPollMsg) tea.Cmd {
	if !m.cloudModeFor(msg.sessionID) {
		return nil
	}
	if msg.sessionID != m.currentSessionID() {
		return nil
	}
	return tea.Batch(m.fetchPreviews(msg.sessionID), m.pollPreviews())
}

// handlePreviewList stores the latest list and announces only URLs that
// were not there before, so a preview is reported once.
func (m *UI) handlePreviewList(msg previewListMsg) tea.Cmd {
	if msg.err != nil {
		return nil
	}
	added := m.previews.Replace(msg.sessionID, msg.previews)
	if msg.sessionID == m.currentSessionID() {
		m.status.SetPreviews(len(msg.previews))
	}
	if len(added) == 0 {
		return nil
	}
	cmds := make([]tea.Cmd, 0, len(added))
	for _, p := range added {
		m.announcePreview(msg.sessionID, p)
		cmds = append(cmds, util.ReportInfo(fmt.Sprintf("Preview open on %d", p.Port)))
	}
	return tea.Batch(cmds...)
}

// announcePreview puts the URL in the conversation itself. A preview is
// the answer to "start something I can look at", so it belongs in the
// chat in the assistant's voice with the full link, not only in a status
// badge or a tool result the user has to expand. The message is built
// locally and never enters the transcript the model sees: the view says
// what the environment did, and the model is not told things it did not
// observe.
func (m *UI) announcePreview(sessionID string, p preview.Preview) {
	if m.com == nil || m.com.Workspace == nil || sessionID != m.currentSessionID() {
		return
	}
	// The URL is plain text, not a markdown link: the renderer prints a
	// link as its label followed by its destination, which showed the
	// same URL twice. A bare URL is also what a person can copy.
	msg := message.Message{
		ID:        fmt.Sprintf("preview-%d-%d", p.Port, time.Now().UnixNano()),
		SessionID: sessionID,
		Role:      message.Assistant,
		CreatedAt: time.Now().Unix(),
		Parts: []message.ContentPart{message.TextContent{
			Text: fmt.Sprintf(
				"**Preview is open on port %d**\n\n"+
					"%s\n\n"+
					"Served from your cloud machine through a capability URL. "+
					"It stays up while this session runs, and it goes away when the session ends.",
				p.Port, p.URL,
			),
		}},
	}
	items := chat.ExtractMessageItems(m.com.Styles, &msg, nil, m.com.Workspace.WorkingDir())
	m.chat.AppendMessages(items...)
	if m.chat.Follow() {
		m.chat.ScrollToBottom()
	}
}

// openLatestPreview opens the most recent preview URL in the system
// browser. The URL is the grant, so this hands over exactly one port.
func (m *UI) openLatestPreview() tea.Cmd {
	list := m.previews.List(m.currentSessionID())
	if len(list) == 0 {
		return util.ReportInfo("No previews yet — start a server on the cloud machine and it will appear here")
	}
	p := list[len(list)-1]
	if err := openURL(p.URL); err != nil {
		return util.ReportError(fmt.Errorf("Could not open the preview: %w", err))
	}
	return util.ReportInfo("Opened preview on " + fmt.Sprint(p.Port))
}

// revokePreviews takes every preview for this session down now. The
// environment also does this when it is disposed, so this is for the case
// where work is done but the environment is still alive.
func (m *UI) revokePreviews() tea.Cmd {
	src := m.previewSourceFor()
	if src == nil {
		return util.ReportInfo("Previews need a cloud machine")
	}
	sessionID := m.currentSessionID()
	if len(m.previews.List(sessionID)) == 0 {
		return util.ReportInfo("No previews to stop")
	}
	return func() tea.Msg {
		return previewRevokedMsg{sessionID: sessionID, err: src.AgentRevokePreviews(context.Background(), sessionID)}
	}
}

func (m *UI) handlePreviewRevoked(msg previewRevokedMsg) tea.Cmd {
	if msg.err != nil {
		return util.ReportError(fmt.Errorf("Could not stop previews: %w", msg.err))
	}
	m.previews.Clear(msg.sessionID)
	if msg.sessionID == m.currentSessionID() {
		m.status.SetPreviews(0)
	}
	return util.ReportInfo("Previews stopped")
}

func openURL(rawURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", rawURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL)
	default:
		cmd = exec.Command("xdg-open", rawURL)
	}
	return cmd.Start()
}
