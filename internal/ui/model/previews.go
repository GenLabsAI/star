package model

import (
	"context"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/preview"
	"github.com/charmbracelet/crush/internal/ui/chat"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// previewPollInterval is how often the TUI asks the edge what the cloud
// machine is publishing. The machine publishes by itself as soon as a
// process starts listening, so the UI only has to notice new URLs.
const previewPollInterval = 4 * time.Second

// previewSource is the workspace capability behind previews. AppWorkspace
// implements it; a remote workspace does not, so the UI probes with a type
// assertion like it does for cloud turns.
type previewSource interface {
	AgentPreviews(ctx context.Context, sessionID string) ([]preview.Preview, error)
}

type previewPollMsg struct {
	sessionID string
}

type previewListMsg struct {
	sessionID string
	previews  []preview.Preview
	err       error
}

// previewRestoreMsg carries the records a thread saved, already checked
// against the edge so a dead link is never shown as an open preview.
type previewRestoreMsg struct {
	sessionID string
	records   []preview.Record
}

// previewRecords returns this UI's saved records for a session.
func (m *UI) previewRecords(sessionID string) []preview.Record {
	if m.previews == nil {
		return nil
	}
	return m.previews[sessionID]
}

func (m *UI) setPreviewRecords(sessionID string, records []preview.Record) {
	if m.previews == nil {
		m.previews = make(map[string][]preview.Record)
	}
	m.previews[sessionID] = records
}

func (m *UI) previewSourceFor() previewSource {
	if m.com == nil || m.com.Workspace == nil {
		return nil
	}
	src, _ := m.com.Workspace.(previewSource)
	return src
}

// startPreviewWatch begins polling for the current session while it runs
// on a cloud machine. It is armed when cloud mode turns on and re-arms
// itself as long as the mode stays on.
func (m *UI) startPreviewWatch() tea.Cmd {
	sessionID := m.currentSessionID()
	if !m.cloudModeFor(sessionID) {
		return nil
	}
	return tea.Batch(m.fetchPreviews(sessionID), m.pollPreviews(sessionID))
}

func (m *UI) pollPreviews(sessionID string) tea.Cmd {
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

// handlePreviewPoll asks the edge and re-arms the next poll. A failed poll
// is silent: the next tick retries, and a transient edge error must not
// fill the transcript.
func (m *UI) handlePreviewPoll(msg previewPollMsg) tea.Cmd {
	if !m.cloudModeFor(msg.sessionID) || msg.sessionID != m.currentSessionID() {
		return nil
	}
	return tea.Batch(m.fetchPreviews(msg.sessionID), m.pollPreviews(msg.sessionID))
}

// handlePreviewList records the latest list and tells the thread about
// what changed: a new URL appears once, and a URL that went away is
// reported as ended instead of staying there looking usable.
func (m *UI) handlePreviewList(msg previewListMsg) tea.Cmd {
	if msg.err != nil {
		return nil
	}
	records := m.previewRecords(msg.sessionID)
	known := make(map[string]int, len(records))
	for i, record := range records {
		known[record.ID] = i
	}
	live := make(map[string]bool, len(msg.previews))
	var added []preview.Preview
	for _, p := range msg.previews {
		live[p.ID] = true
		if _, ok := known[p.ID]; ok {
			records[known[p.ID]].EndedAt = time.Time{}
			continue
		}
		records = append(records, preview.Record{Preview: p, SessionID: msg.sessionID})
		added = append(added, p)
	}
	var ended []preview.Record
	for i := range records {
		if !records[i].Live() || live[records[i].ID] {
			continue
		}
		records[i].EndedAt = time.Now()
		ended = append(ended, records[i])
	}
	if len(added) == 0 && len(ended) == 0 {
		return nil
	}
	m.setPreviewRecords(msg.sessionID, records)
	if err := preview.SaveRecords(msg.sessionID, records); err != nil {
		return util.ReportError(err)
	}
	var cmds []tea.Cmd
	for _, p := range added {
		if msg.sessionID == m.currentSessionID() {
			m.announcePreviewLine(msg.sessionID, previewText(p))
			cmds = append(cmds, util.ReportInfo(fmt.Sprintf("Preview open on %d", p.Port)))
		}
	}
	for _, record := range ended {
		if msg.sessionID == m.currentSessionID() {
			m.announcePreviewLine(msg.sessionID, previewEndedText(record))
		}
	}
	return tea.Batch(cmds...)
}

// restorePreviews reads the thread's saved records and checks the ones
// believed open, so a thread reopened later either shows its link or says
// plainly that it has ended.
func (m *UI) restorePreviews(sessionID string) tea.Cmd {
	if sessionID == "" {
		return nil
	}
	return func() tea.Msg {
		records := preview.LoadRecords(sessionID)
		if len(records) == 0 {
			return previewRestoreMsg{sessionID: sessionID}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*previewPollInterval)
		defer cancel()
		for i := range records {
			if !records[i].Live() {
				continue
			}
			if !preview.Alive(ctx, records[i].URL) {
				records[i].EndedAt = time.Now()
			}
		}
		return previewRestoreMsg{sessionID: sessionID, records: records}
	}
}

// handlePreviewRestore puts the saved links back into the transcript. A
// live one is announced as open; a dead one says it ended and that the
// link no longer works.
func (m *UI) handlePreviewRestore(msg previewRestoreMsg) tea.Cmd {
	if len(msg.records) == 0 {
		return nil
	}
	kept := msg.records[:0]
	for _, record := range msg.records {
		if preview.IsBrowserDebugProcess(record.Process) {
			continue
		}
		kept = append(kept, record)
	}
	msg.records = kept
	m.setPreviewRecords(msg.sessionID, msg.records)
	if msg.sessionID != m.currentSessionID() {
		return nil
	}
	for _, record := range msg.records {
		if record.Live() {
			m.announcePreviewLine(msg.sessionID, previewText(record.Preview))
			continue
		}
		m.announcePreviewLine(msg.sessionID, previewEndedText(record))
	}
	return nil
}

// announcePreviewLine adds one line to the conversation in the assistant's
// voice. The line is built locally and never enters the transcript the
// model sees: it reports what the machine did, not something the model
// observed. The URL sits on its own line so a long capability link is not
// clipped.
func (m *UI) announcePreviewLine(sessionID, text string) {
	if m.com == nil || m.com.Workspace == nil || sessionID != m.currentSessionID() {
		return
	}
	msg := message.Message{
		ID:        fmt.Sprintf("preview-%d", time.Now().UnixNano()),
		SessionID: sessionID,
		Role:      message.Assistant,
		CreatedAt: time.Now().Unix(),
		Parts:     []message.ContentPart{message.TextContent{Text: text}},
	}
	items := chat.ExtractMessageItems(m.com.Styles, &msg, nil, m.com.Workspace.WorkingDir())
	m.chat.AppendMessages(items...)
	if m.chat.Follow() {
		m.chat.ScrollToBottom()
	}
}

func previewText(p preview.Preview) string {
	return fmt.Sprintf(
		"**Preview is open on port %d**\n\n"+
			"%s\n\n"+
			"Served from your cloud machine. It stays up while this session runs, "+
			"and it goes away when the session ends.",
		p.Port, p.URL,
	)
}

func previewEndedText(record preview.Record) string {
	return fmt.Sprintf(
		"**Preview on port %d has ended**\n\n"+
			"It was at %s\n\n"+
			"That link no longer works: a preview goes away with its cloud session. "+
			"Ask again and the new link appears here.",
		record.Port, record.URL,
	)
}
