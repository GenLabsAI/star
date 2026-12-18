package dialog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/question"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/crush/internal/watchtower"
	"github.com/charmbracelet/crush/internal/workspace"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/dustin/go-humanize"
)

// WatchtowerID is the identifier for the watchtower screen.
const WatchtowerID = "watchtower"

// The screen refreshes on its own, with no key pressed. Two seconds is
// quick enough to read as live and slow enough that the account API is
// not hammered by a screen left open all day. The animation tick is small
// so running glyphs and the age indicator stay alive between refreshes.
const (
	watchtowerRefreshInterval = 2 * time.Second
	watchtowerTickInterval    = 500 * time.Millisecond
	watchtowerMaxHelpers      = 2
	watchtowerTranscript      = 30
	watchtowerPanX            = 16
	watchtowerPanY            = 4
	// cardGapX and cardGapY keep neighbouring cards apart without lining
	// them up in rows.
	watchtowerCardGapX = 3
	watchtowerCardGapY = 2
)

var watchtowerSpinnerFrames = []string{styles.ToolPending}

// Watchtower is the whole-screen view of every agent that is running,
// waiting on a person, or finished and not yet opened. It reads the
// account's threads, runs and events, and this machine's sessions.
type Watchtower struct {
	com *common.Common
	svc *watchtower.Service

	snap     watchtower.Snapshot
	loaded   bool
	selected int
	// selectedID follows the selected card across refreshes so the
	// selection does not jump when the order changes.
	selectedID string
	// camX and camY scroll the canvas when the cards are larger than the
	// screen. needReveal asks the next draw to pan back to the focused
	// card after the selection moved.
	camX, camY    int
	needReveal    bool
	lastLayout    canvasLayout
	lastLayoutSig string
	lastViewW     int
	lastViewH     int

	// expanded is the card showing its question form in place, or -1.
	expanded      int
	expandedID    string
	expandedBatch string
	form          *QuestionForm
	notice        string
	noticeUntil   time.Time
	// queuedCmd is a command a form callback queued for the next key
	// handler to return (the form's OnAnswer cannot return one itself).
	queuedCmd tea.Cmd

	detail       bool
	detailID     string
	detailRow    watchtower.Session
	detailScroll int
	// stream is the live hub SSE stream for the open cloud card. Every
	// read re-arms itself; seq drops frames from a closed stream.
	stream       *cloud.HubStream
	streamCtx    context.Context
	streamCancel context.CancelFunc
	streaming    bool
	streamSeq    uint64
	streamErr    string
	// promptOpen is the in-place prompt input in the live view.
	promptOpen bool
	promptText string

	loading     bool
	lastRefresh time.Time
	tickFrame   int
	err         string

	width  int
	height int
	help   help.Model

	keyMap struct {
		Move   key.Binding
		Pan    key.Binding
		Open   key.Binding
		Close  key.Binding
		Back   key.Binding
		Scroll key.Binding
		Prompt key.Binding
		Stop   key.Binding
		Send   key.Binding
		Quit   key.Binding
	}
}

var _ Dialog = (*Watchtower)(nil)

// watchtowerLocal adapts the workspace to what the screen reads locally.
type watchtowerLocal struct {
	ws workspace.Workspace
}

func (l watchtowerLocal) ListSessions(ctx context.Context) ([]session.Session, error) {
	return l.ws.ListSessions(ctx)
}

func (l watchtowerLocal) Busy(sessionID string) bool {
	return l.ws.AgentIsReady() && l.ws.AgentIsSessionBusy(sessionID)
}

// NewWatchtower builds the screen over this machine and the account. The
// optional pending function returns the question batches waiting on this
// machine, so local waiting cards can be answered in place.
func NewWatchtower(com *common.Common, pending ...func() []question.Request) *Watchtower {
	machine, _ := os.Hostname()
	cursors := ""
	seenPath := ""
	if cfg := com.Config(); cfg != nil && cfg.Options != nil && cfg.Options.DataDirectory != "" {
		cursors = filepath.Join(cfg.Options.DataDirectory, "threads")
		seenPath = filepath.Join(cfg.Options.DataDirectory, "watchtower-seen.json")
	}
	var local watchtower.Local
	if com.Workspace != nil {
		local = watchtowerLocal{ws: com.Workspace}
	}
	svc := watchtower.New(watchtower.AccountFromEnv(), local, machine, cursors, seenPath)
	if len(pending) > 0 && pending[0] != nil {
		svc.SetPendingProvider(pending[0])
	}
	return newWatchtower(com, svc)
}

// newWatchtower builds the screen over a given service, for tests.
func newWatchtower(com *common.Common, svc *watchtower.Service) *Watchtower {
	w := &Watchtower{com: com, svc: svc, loading: true, expanded: -1}
	w.help = help.New()
	w.help.Styles = com.Styles.DialogHelpStyles()
	w.keyMap.Move = key.NewBinding(
		key.WithKeys("up", "down", "left", "right", "h", "j", "k", "l"),
		key.WithHelp("←↑↓→/hjkl", "move"),
	)
	w.keyMap.Pan = key.NewBinding(
		key.WithKeys("shift+up", "shift+down", "shift+left", "shift+right", "K", "J", "H", "L"),
		key.WithHelp("shift+←↑↓→/HJKL", "pan"),
	)
	w.keyMap.Open = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open"))
	w.keyMap.Close = CloseKey
	w.keyMap.Back = escKey("back")
	w.keyMap.Scroll = upDownKey("scroll")
	w.keyMap.Prompt = key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "prompt"))
	w.keyMap.Stop = key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "stop run"))
	w.keyMap.Send = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "send"))
	w.keyMap.Quit = key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "close"))
	return w
}

// Messages for the live hub stream and async hub actions.
type watchtowerStreamMsg struct {
	seq   uint64
	event cloud.HubStreamEvent
	err   error
}

type watchtowerActionResultMsg struct {
	kind  string
	rowID string
	text  string
	res   cloud.HubActionResult
	err   error
}

// ID implements Dialog.
func (w *Watchtower) ID() string { return WatchtowerID }

// Start kicks the first refresh and the ticker that keeps the screen
// live. It is called once when the screen opens.
func (w *Watchtower) Start() tea.Cmd {
	w.loading = true
	w.lastRefresh = time.Now()
	return tea.Batch(w.refreshCmd(), w.tickCmd())
}

// SetSnapshot installs data directly, for tests and screenshots.
func (w *Watchtower) SetSnapshot(snap watchtower.Snapshot) {
	snap.Sessions = visibleSessions(snap.Sessions)
	w.snap = snap
	w.loaded = true
	w.loading = false
	w.err = snap.AccountErr
	w.lastRefresh = snap.At
	if w.lastRefresh.IsZero() {
		w.lastRefresh = time.Now()
	}
	w.afterSnapshot()
}

// Sessions exposes what is drawn, for tests.
func (w *Watchtower) Sessions() []watchtower.Session { return w.snap.Sessions }

func (w *Watchtower) tickCmd() tea.Cmd {
	return tea.Tick(watchtowerTickInterval, func(time.Time) tea.Msg {
		return watchtowerTickMsg{}
	})
}

func (w *Watchtower) refreshCmd() tea.Cmd {
	svc := w.svc
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return watchtowerSnapshotMsg{snap: svc.Refresh(ctx)}
	}
}

type watchtowerTickMsg struct{}

type watchtowerSnapshotMsg struct {
	snap watchtower.Snapshot
}

// HandleMsg implements Dialog.
func (w *Watchtower) HandleMsg(msg tea.Msg) Action {
	switch msg := msg.(type) {
	case watchtowerTickMsg:
		w.tickFrame++
		// One refresh at a time. The account can be slow, so the next
		// refresh waits instead of piling requests on the same lock.
		if !w.loading && time.Since(w.lastRefresh) >= watchtowerRefreshInterval {
			w.loading = true
			return ActionCmd{tea.Batch(w.tickCmd(), w.refreshCmd())}
		}
		return ActionCmd{w.tickCmd()}
	case watchtowerSnapshotMsg:
		snap := msg.snap
		snap.Sessions = visibleSessions(snap.Sessions)
		w.snap = snap
		w.loaded = true
		w.loading = false
		w.err = snap.AccountErr
		w.lastRefresh = time.Now()
		if w.notice != "" && (w.noticeUntil.IsZero() || time.Now().After(w.noticeUntil)) {
			w.notice = ""
			w.noticeUntil = time.Time{}
		}
		w.afterSnapshot()
		return nil
	case watchtowerStreamMsg:
		return w.handleStreamMsg(msg)
	case watchtowerActionResultMsg:
		return w.handleActionResult(msg)
	case tea.KeyPressMsg:
		return w.handleKey(msg)
	case tea.PasteMsg:
		if w.detail && w.promptOpen {
			w.promptText += msg.Content
			return nil
		}
		if w.expanded >= 0 && w.form != nil {
			if cmd := w.form.HandlePaste(msg); cmd != nil {
				return ActionCmd{Cmd: cmd}
			}
		}
	}
	return nil
}

func (w *Watchtower) handleKey(msg tea.KeyPressMsg) Action {
	if w.detail {
		return w.handleDetailKey(msg)
	}
	if w.expanded >= 0 && w.form != nil {
		_, cmd := w.form.HandleKey(msg)
		if w.queuedCmd != nil {
			queued := w.queuedCmd
			w.queuedCmd = nil
			if cmd != nil {
				return ActionCmd{tea.Batch(cmd, queued)}
			}
			return ActionCmd{queued}
		}
		if cmd != nil {
			return ActionCmd{Cmd: cmd}
		}
		return nil
	}
	switch msg.String() {
	case "esc", "q":
		w.stopStream()
		return ActionClose{}
	case "up", "k":
		w.moveSelection(dirUp)
	case "down", "j":
		w.moveSelection(dirDown)
	case "left", "h":
		w.moveSelection(dirLeft)
	case "right", "l":
		w.moveSelection(dirRight)
	case "shift+up", "K":
		w.pan(0, -watchtowerPanY)
	case "shift+down", "J":
		w.pan(0, watchtowerPanY)
	case "shift+left", "H":
		w.pan(-watchtowerPanX, 0)
	case "shift+right", "L":
		w.pan(watchtowerPanX, 0)
	case "enter":
		return w.openSelected()
	}
	return nil
}

// closeDetail leaves the live view and returns to the canvas.
func (w *Watchtower) closeDetail() {
	w.stopStream()
	w.detail = false
	w.detailID = ""
	w.detailRow = watchtower.Session{}
	w.detailScroll = 0
	w.promptOpen = false
	w.promptText = ""
	w.streamErr = ""
	w.needReveal = true
	w.clampSelection()
}

// stopStream ends the live hub stream for the open card.
func (w *Watchtower) stopStream() {
	w.streamSeq++
	w.streaming = false
	if w.streamCancel != nil {
		w.streamCancel()
		w.streamCancel = nil
	}
	w.streamCtx = nil
	if w.stream != nil {
		w.stream.Close()
		w.stream = nil
	}
}

// startStream opens the hub's SSE stream for one cloud thread and returns
// the first read command, or nil when there is nothing to stream.
func (w *Watchtower) startStream(row watchtower.Session) tea.Cmd {
	w.stopStream()
	if row.ThreadID == "" {
		return nil
	}
	if w.svc == nil || w.svc.Hub() == nil {
		w.streamErr = "Sign in to watch this cloud thread live."
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.streamCtx = ctx
	w.streamCancel = cancel
	w.stream = w.svc.Hub().NewHubStream(row.ThreadID, "")
	w.streamSeq++
	w.streaming = true
	w.streamErr = ""
	return w.streamReadCmd()
}

func (w *Watchtower) streamReadCmd() tea.Cmd {
	stream, ctx, seq := w.stream, w.streamCtx, w.streamSeq
	if stream == nil || ctx == nil {
		return nil
	}
	return func() tea.Msg {
		ev, err := stream.Next(ctx)
		return watchtowerStreamMsg{seq: seq, event: ev, err: err}
	}
}

// openDetail opens the live view of a cloud (or other-machine) card.
func (w *Watchtower) openDetail(row watchtower.Session) Action {
	w.detail = true
	w.detailID = row.ID
	w.detailRow = row
	w.detailScroll = 1 << 20
	w.promptOpen = false
	w.promptText = ""
	w.streamErr = ""
	if cmd := w.startStream(row); cmd != nil {
		return ActionCmd{cmd}
	}
	return nil
}

func (w *Watchtower) handleDetailKey(msg tea.KeyPressMsg) Action {
	if w.promptOpen {
		switch msg.String() {
		case "esc":
			w.promptOpen = false
			w.promptText = ""
		case "enter":
			text := strings.TrimSpace(w.promptText)
			if text == "" {
				return nil
			}
			row := w.detailRow
			if w.svc == nil || w.svc.Hub() == nil {
				w.notice = "Can't send a prompt: sign in to use cloud threads."
				return nil
			}
			hub := w.svc.Hub()
			threadID, rowID := row.ThreadID, row.ID
			w.promptOpen = false
			return ActionCmd{func() tea.Msg {
				ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
				defer cancel()
				res, err := hub.HubPrompt(ctx, threadID, text)
				return watchtowerActionResultMsg{kind: "prompt", rowID: rowID, text: text, res: res, err: err}
			}}
		case "backspace":
			runes := []rune(w.promptText)
			if len(runes) > 0 {
				w.promptText = string(runes[:len(runes)-1])
			}
		case "ctrl+u":
			w.promptText = ""
		default:
			if msg.Text != "" {
				w.promptText += msg.Text
			}
		}
		return nil
	}
	switch msg.String() {
	case "esc":
		w.closeDetail()
	case "q":
		w.stopStream()
		return ActionClose{}
	case "p":
		if w.detailRow.ThreadID == "" {
			return nil
		}
		w.promptOpen = true
		w.promptText = ""
	case "x":
		return w.cancelDetailRun()
	case "enter":
		if w.detailRow.ThreadID != "" && w.detailRow.Question != nil {
			return w.answerFromDetail()
		}
	case "up", "k":
		w.detailScroll = max(0, w.detailScroll-1)
	case "down", "j":
		w.detailScroll++
	case "pgup":
		w.detailScroll = max(0, w.detailScroll-w.detailPage())
	case "pgdown":
		w.detailScroll += w.detailPage()
	}
	return nil
}

// answerFromDetail closes the live view and opens the same inline form a
// local waiting card uses on this card.
func (w *Watchtower) answerFromDetail() Action {
	row := w.detailRow
	w.selectedID = row.ID
	idx := w.indexOfID(row.ID)
	w.closeDetail()
	if idx < 0 || idx >= len(w.snap.Sessions) {
		idx = w.indexOfID(row.ID)
	}
	if idx >= 0 && idx < len(w.snap.Sessions) {
		w.selected = idx
		w.openForm(idx)
	}
	return nil
}

// cancelDetailRun asks the hub to stop the thread's run and reports exactly
// what the hub said.
func (w *Watchtower) cancelDetailRun() Action {
	row := w.detailRow
	if row.ThreadID == "" {
		return nil
	}
	if w.svc == nil || w.svc.Hub() == nil {
		w.notice = "Can't stop the run: sign in to use cloud threads."
		return nil
	}
	hub := w.svc.Hub()
	threadID, rowID := row.ThreadID, row.ID
	return ActionCmd{func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		res, err := hub.HubCancel(ctx, threadID)
		return watchtowerActionResultMsg{kind: "cancel", rowID: rowID, res: res, err: err}
	}}
}

// handleStreamMsg applies one SSE frame to the live view and re-arms the
// next read. A dropped stream reconnects inside HubStream with its cursor.
func (w *Watchtower) handleStreamMsg(msg watchtowerStreamMsg) Action {
	if msg.seq != w.streamSeq {
		return nil
	}
	if msg.err != nil {
		w.streaming = false
		if errors.Is(msg.err, io.EOF) || errors.Is(msg.err, context.Canceled) {
			return nil
		}
		w.streamErr = msg.err.Error()
		return nil
	}
	ev := msg.event
	if ev.Event == "end" {
		if state, ok := cloud.ParseHubState(ev.Data); ok {
			w.applyDetailState(state)
		}
		// Keep the stream armed: HubStream reconnects with its saved cursor
		// after a short pause, so a later run on this thread stays live too.
		if w.streaming {
			return ActionCmd{w.streamReadCmd()}
		}
		return nil
	}
	if state, ok := cloud.ParseHubState(ev.Data); ok {
		w.applyDetailState(state)
		return ActionCmd{w.streamReadCmd()}
	}
	if q := hubFrameQuestion(ev); q != nil {
		w.applyDetailQuestion(q)
		return ActionCmd{w.streamReadCmd()}
	}
	if text := hubFrameText(ev.Data); text != "" {
		w.appendLiveEvent(watchtower.Event{At: time.Now(), Kind: "live", Role: "assistant", Text: text})
	}
	if w.streaming {
		return ActionCmd{w.streamReadCmd()}
	}
	return nil
}

// hubFrameQuestion extracts a pending question carried on its own stream
// frame (a permission request or elicitation frame).
func hubFrameQuestion(ev cloud.HubStreamEvent) *cloud.HubQuestion {
	lowerEvent := strings.ToLower(ev.Event)
	if !strings.Contains(lowerEvent, "question") && !strings.Contains(lowerEvent, "permission") && !strings.Contains(lowerEvent, "elicitation") && !strings.Contains(lowerEvent, "request") {
		// Also look at the payload method: ACP frames arrive as updates.
		data := strings.ToLower(string(ev.Data))
		if !strings.Contains(data, "session/request_permission") && !strings.Contains(data, "elicitation/create") {
			return nil
		}
	}
	q := cloud.ParseHubQuestion(ev.Data)
	if q == nil || (q.Method == "" && q.Prompt == "" && len(q.Options) == 0) {
		return nil
	}
	if !strings.Contains(q.Method, "permission") && !strings.Contains(q.Method, "elicitation") {
		return nil
	}
	return q
}

// hubFrameText extracts streamed text from an ACP session/update frame.
func hubFrameText(data json.RawMessage) string {
	var frame struct {
		Method string `json:"method"`
		Params struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
				Content       struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
				Title  string `json:"title"`
				Status string `json:"status"`
			} `json:"update"`
		} `json:"params"`
	}
	if err := json.Unmarshal(data, &frame); err != nil {
		return ""
	}
	u := frame.Params.Update
	switch u.SessionUpdate {
	case "agent_message_chunk", "agent_thought_chunk":
		return u.Content.Text
	case "tool_call":
		if u.Title != "" {
			return "tool: " + u.Title
		}
	case "tool_call_update":
		if u.Title != "" && u.Status != "" {
			return "tool " + u.Status + ": " + u.Title
		}
	}
	return ""
}

// appendLiveEvent adds one streamed line to the live view without
// repeating a line the thread transcript already carries.
func (w *Watchtower) appendLiveEvent(ev watchtower.Event) {
	text := strings.Join(strings.Fields(ev.Text), " ")
	if text == "" {
		return
	}
	ev.Text = text
	for i := 0; i < len(w.detailRow.Recent) && i < 20; i++ {
		existing := strings.Join(strings.Fields(w.detailRow.Recent[i].Text), " ")
		if existing == text || strings.Contains(existing, text) {
			return
		}
	}
	w.detailRow.Recent = append([]watchtower.Event{ev}, w.detailRow.Recent...)
	if len(w.detailRow.Recent) > 80 {
		w.detailRow.Recent = w.detailRow.Recent[:80]
	}
}

func (w *Watchtower) applyDetailState(state cloud.HubState) {
	row := &w.detailRow
	if state.RunID != "" {
		row.RunID = state.RunID
	}
	row.Live = state.Live
	row.Attached = state.Attached
	row.SteeringSupported = state.SteeringSupported
	row.Queued = nil
	for _, p := range state.QueuedPrompts {
		if t := strings.TrimSpace(p.Text); t != "" {
			row.Queued = append(row.Queued, t)
		}
	}
	if st := strings.ToLower(strings.TrimSpace(state.State)); st != "" && st != "unknown" {
		row.State = watchtower.StateFor(st)
	}
	if q := cloud.ParseHubQuestion(state.PendingQuestion); q != nil {
		row.HubQuestion = q
		row.Question = watchtower.QuestionFromHub(q, row.ThreadID, row.RunID)
		row.State = watchtower.StateWaiting
	} else if row.State != watchtower.StateWaiting {
		row.HubQuestion = nil
		row.Question = nil
	}
	if idx := w.indexOfID(w.detailID); idx >= 0 && idx < len(w.snap.Sessions) {
		card := &w.snap.Sessions[idx]
		card.State = row.State
		card.Live = row.Live
		card.Attached = row.Attached
		card.Queued = append([]string(nil), row.Queued...)
		card.RunID = row.RunID
		card.Question = row.Question
		card.HubQuestion = row.HubQuestion
		w.lastLayoutSig = ""
	}
}

func (w *Watchtower) applyDetailQuestion(q *cloud.HubQuestion) {
	row := &w.detailRow
	row.HubQuestion = q
	row.Question = watchtower.QuestionFromHub(q, row.ThreadID, row.RunID)
	row.State = watchtower.StateWaiting
	if idx := w.indexOfID(w.detailID); idx >= 0 && idx < len(w.snap.Sessions) {
		w.snap.Sessions[idx].State = watchtower.StateWaiting
		w.snap.Sessions[idx].Question = row.Question
		w.snap.Sessions[idx].HubQuestion = q
		w.lastLayoutSig = ""
	}
}

func (w *Watchtower) handleActionResult(msg watchtowerActionResultMsg) Action {
	row, _ := w.rowByID(msg.rowID)
	title := firstText(row.Title, "the cloud thread")
	if msg.err != nil {
		switch msg.kind {
		case "prompt":
			w.promptOpen = true
			w.promptText = msg.text
			w.notice = "Prompt failed: " + msg.err.Error()
		case "answer":
			w.notice = "Answer failed: " + msg.err.Error()
		case "cancel":
			w.notice = "Stop failed: " + msg.err.Error()
		default:
			w.notice = msg.err.Error()
		}
		return nil
	}
	actor := hubActorLabel(&msg.res)
	by := ""
	if actor != "" {
		by = " (recorded as by " + actor + ")"
	}
	switch msg.kind {
	case "prompt":
		w.promptOpen = false
		w.promptText = ""
		if len(msg.res.QueuedPrompts) > 0 {
			texts := make([]string, 0, len(msg.res.QueuedPrompts))
			for _, p := range msg.res.QueuedPrompts {
				if t := strings.TrimSpace(p.Text); t != "" {
					texts = append(texts, t)
				}
			}
			row.Queued = texts
		}
		switch {
		case msg.res.Queued:
			pos := msg.res.QueuePosition
			if pos > 0 {
				w.notice = fmt.Sprintf("Prompt queued at position %d for %s; it runs after the active run%s.", pos, title, by)
			} else {
				w.notice = fmt.Sprintf("Prompt queued for %s; it runs after the active run%s.", title, by)
			}
		case msg.res.Sent:
			w.notice = fmt.Sprintf("Prompt sent to %s%s.", title, by)
		default:
			reason := msg.res.Reason
			if reason == "" {
				reason = "the hub did not report it sent"
			}
			w.notice = fmt.Sprintf("Prompt recorded on %s, but not sent yet: %s%s.", title, reason, by)
		}
	case "answer":
		w.collapseExpanded()
		if idx := w.indexOfID(msg.rowID); idx >= 0 && idx < len(w.snap.Sessions) {
			w.snap.Sessions[idx].Question = nil
			w.snap.Sessions[idx].HubQuestion = nil
			if w.snap.Sessions[idx].State == watchtower.StateWaiting {
				w.snap.Sessions[idx].State = watchtower.StateRunning
			}
		}
		if w.detailID == msg.rowID {
			w.detailRow.Question = nil
			w.detailRow.HubQuestion = nil
			if w.detailRow.State == watchtower.StateWaiting {
				w.detailRow.State = watchtower.StateRunning
			}
		}
		w.notice = fmt.Sprintf("You answered %s: %s%s.", title, msg.text, by)
	case "cancel":
		if msg.res.Delivered {
			w.notice = fmt.Sprintf("You asked %s to stop; the live runner received it%s.", title, by)
		} else {
			w.notice = fmt.Sprintf("You asked %s to stop, but no live runner received it (recorded only)%s.", title, by)
		}
	}
	w.noticeUntil = time.Now().Add(20 * time.Second)
	w.needReveal = true
	return ActionCmd{w.refreshCmd()}
}

func (w *Watchtower) rowByID(id string) (watchtower.Session, bool) {
	if id == "" {
		return watchtower.Session{}, false
	}
	if w.detailID == id {
		return w.detailRow, true
	}
	if idx := w.indexOfID(id); idx >= 0 {
		return w.snap.Sessions[idx], true
	}
	return watchtower.Session{}, false
}

func hubActorLabel(res *cloud.HubActionResult) string {
	if res == nil || res.Event == nil {
		return ""
	}
	actorAny, ok := res.Event.Payload["actor"]
	if !ok {
		return ""
	}
	data, err := json.Marshal(actorAny)
	if err != nil {
		return ""
	}
	var actor cloud.HubActor
	if json.Unmarshal(data, &actor) != nil {
		return ""
	}
	return actor.Label()
}

func (w *Watchtower) afterSnapshot() {
	if w.detail && w.detailID != "" {
		if idx := w.indexOfID(w.detailID); idx >= 0 {
			w.detailRow = w.snap.Sessions[idx]
		} else if w.detailRow.Active() {
			// A finished remote card leaves the list when opened; keep the
			// open live view until the owner closes it.
		}
	}
	w.restoreSelection()
	w.syncExpanded()
	w.clampSelection()
	w.needReveal = true
	w.lastLayoutSig = ""
	if len(w.snap.Sessions) == 0 {
		w.collapseExpanded()
	}
}

func (w *Watchtower) indexOfID(id string) int {
	if id == "" {
		return -1
	}
	for i, row := range w.snap.Sessions {
		if row.ID == id {
			return i
		}
	}
	return -1
}

func (w *Watchtower) restoreSelection() {
	if idx := w.indexOfID(w.selectedID); idx >= 0 {
		w.selected = idx
	}
}

func (w *Watchtower) selectCard(idx int) {
	if idx < 0 || idx >= len(w.snap.Sessions) {
		return
	}
	if w.selected != idx {
		w.needReveal = true
	}
	w.selected = idx
	w.selectedID = w.snap.Sessions[idx].ID
}

func (w *Watchtower) clampSelection() {
	if len(w.snap.Sessions) == 0 {
		w.selected = 0
		w.selectedID = ""
		return
	}
	w.selected = max(0, min(len(w.snap.Sessions)-1, w.selected))
	if w.selectedID == "" || w.indexOfID(w.selectedID) < 0 {
		w.selectedID = w.snap.Sessions[w.selected].ID
	}
}

// syncExpanded keeps the open question card attached to its session across
// refreshes, and collapses it once the question is resolved.
func (w *Watchtower) syncExpanded() {
	if w.form == nil || w.expandedID == "" {
		w.collapseExpanded()
		return
	}
	idx := w.indexOfID(w.expandedID)
	if idx < 0 {
		w.collapseExpanded()
		return
	}
	row := w.snap.Sessions[idx]
	if row.Question == nil || row.State != watchtower.StateWaiting {
		w.collapseExpanded()
		return
	}
	w.expanded = idx
	if row.Question.ID != w.expandedBatch {
		w.openForm(idx)
	}
}

func (w *Watchtower) openForm(idx int) {
	if idx < 0 || idx >= len(w.snap.Sessions) {
		return
	}
	row := w.snap.Sessions[idx]
	if row.Question == nil {
		return
	}
	w.stopStream()
	w.detail = false
	w.detailID = ""
	w.expanded = idx
	w.expandedID = row.ID
	w.expandedBatch = row.Question.ID
	w.selected = idx
	w.selectedID = row.ID
	w.needReveal = true
	form := NewQuestionForm(w.com.Styles, *row.Question)
	form.OnAnswer = func(ans []question.Answer) {
		w.submitAnswer(ans)
	}
	form.OnCancel = func() {
		w.collapseExpanded()
	}
	form.SetFocused(true)
	w.form = form
	w.lastLayoutSig = ""
}

func (w *Watchtower) collapseExpanded() {
	w.expanded = -1
	w.expandedID = ""
	w.expandedBatch = ""
	w.form = nil
	w.lastLayoutSig = ""
}

// submitAnswer sends the answer through the workspace's question route for
// a local card, or through the hub answer route for a cloud card. It never
// pretends an answer was sent.
func (w *Watchtower) submitAnswer(responses []question.Answer) {
	idx := w.expanded
	if idx < 0 || idx >= len(w.snap.Sessions) || w.form == nil {
		w.collapseExpanded()
		return
	}
	row := w.snap.Sessions[idx]
	batchID := w.expandedBatch
	if batchID == "" {
		batchID = w.form.BatchID
	}
	if row.ThreadID != "" {
		w.submitHubAnswer(row, responses)
		return
	}
	if w.com == nil || w.com.Workspace == nil {
		w.notice = "Can't send this answer from here: no workspace connection."
		return
	}
	if !w.com.Workspace.QuestionAnswer(batchID, responses) {
		w.collapseExpanded()
		w.notice = "That question was already answered."
		return
	}
	// The answer was taken. Show the card back on the canvas as running
	// until the next refresh replaces the snapshot with the real state.
	if idx < len(w.snap.Sessions) {
		w.snap.Sessions[idx].Question = nil
		if w.snap.Sessions[idx].State == watchtower.StateWaiting {
			w.snap.Sessions[idx].State = watchtower.StateRunning
			w.snap.Sessions[idx].LastActivity = time.Now()
		}
	}
	w.collapseExpanded()
	w.notice = "Answer sent to " + firstText(row.Title, "the agent") + "."
	w.needReveal = true
	w.selectedID = row.ID
}

// submitHubAnswer queues the hub answer call and lets handleActionResult
// report the real reply and only then close the form.
func (w *Watchtower) submitHubAnswer(row watchtower.Session, responses []question.Answer) {
	if w.svc == nil || w.svc.Hub() == nil {
		w.notice = "Can't send this answer: sign in to use cloud threads."
		return
	}
	var ans question.Answer
	if len(responses) > 0 {
		ans = responses[0]
	}
	q := row.HubQuestion
	if q == nil {
		q = &cloud.HubQuestion{}
	}
	payload := watchtower.HubAnswerFor(q, ans)
	label := ans.FillInText
	if len(ans.SelectedIDs) > 0 {
		label = ans.SelectedIDs[0]
		for _, opt := range q.Options {
			if opt.ID == label && opt.Label != "" {
				label = opt.Label
				break
			}
		}
	}
	if label == "" && ans.Yes != nil {
		if *ans.Yes {
			label = "yes"
		} else {
			label = "no"
		}
	}
	if label == "" {
		label = "answer"
	}
	hub := w.svc.Hub()
	threadID, runID, rowID := row.ThreadID, row.RunID, row.ID
	w.queuedCmd = func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		res, err := hub.HubAnswer(ctx, threadID, runID, payload)
		return watchtowerActionResultMsg{kind: "answer", rowID: rowID, text: label, res: res, err: err}
	}
}

// openSelected expands a waiting card that can be answered here. Otherwise
// it opens the conversation when this machine owns it, or the live hub view
// for a cloud or other-machine thread.
func (w *Watchtower) openSelected() Action {
	row, ok := w.selectedRow()
	if !ok {
		return nil
	}
	if row.State == watchtower.StateWaiting && row.Question != nil {
		if w.expanded != w.selected || w.form == nil {
			w.openForm(w.selected)
		}
		return nil
	}
	w.markSeen(row)
	if row.LocalSessionID == "" {
		return w.openDetail(row)
	}
	return ActionSelectSession{Session: session.Session{ID: row.LocalSessionID, Title: row.Title}}
}

// markSeen saves that the owner opened this agent and drops a finished
// card from the canvas right away; the next refresh would drop it too.
func (w *Watchtower) markSeen(row watchtower.Session) {
	if w.svc != nil {
		w.svc.MarkSeen(row)
	}
	if row.Active() {
		return
	}
	filtered := w.snap.Sessions[:0]
	for _, s := range w.snap.Sessions {
		if s.ID != row.ID {
			filtered = append(filtered, s)
		}
	}
	w.snap.Sessions = filtered
	w.clampSelection()
	w.lastLayoutSig = ""
	w.needReveal = true
}

func visibleSessions(rows []watchtower.Session) []watchtower.Session {
	out := make([]watchtower.Session, 0, len(rows))
	for _, row := range rows {
		if !row.Active() && row.Seen {
			continue
		}
		out = append(out, row)
	}
	return out
}

func (w *Watchtower) selectedRow() (watchtower.Session, bool) {
	if w.selected < 0 || w.selected >= len(w.snap.Sessions) {
		return watchtower.Session{}, false
	}
	return w.snap.Sessions[w.selected], true
}

// -- Canvas layout -------------------------------------------------------

type watchtowerCardKind int

const (
	cardKindTiny     watchtowerCardKind = iota // Running cards sit small at the edges.
	cardKindSmall                              // Done, failed, stopped and starting cards.
	cardKindBig                                // Waiting cards are larger and central.
	cardKindExpanded                           // The open waiting card with its form.
)

type canvasCard struct {
	index    int
	x, y     int
	w, h     int
	kind     watchtowerCardKind
	expanded bool
}

type canvasLayout struct {
	cards         []canvasCard
	width, height int
}

func (l canvasLayout) card(index int) (canvasCard, bool) {
	for _, c := range l.cards {
		if c.index == index {
			return c, true
		}
	}
	return canvasCard{}, false
}

func clampInt(v, lo, hi int) int {
	if hi < lo {
		hi = lo
	}
	return max(lo, min(hi, v))
}

func clampFloat(v, lo, hi float64) float64 {
	if hi < lo {
		hi = lo
	}
	return math.Max(lo, math.Min(hi, v))
}

func cardKindFor(row watchtower.Session) watchtowerCardKind {
	switch row.State {
	case watchtower.StateWaiting:
		return cardKindBig
	case watchtower.StateRunning:
		return cardKindTiny
	default:
		return cardKindSmall
	}
}

// watchtowerCardSize gives each state its own footprint: waiting cards are
// big, done and failed cards are small, and running cards are smaller still.
func watchtowerCardSize(kind watchtowerCardKind, viewW int) (int, int) {
	switch kind {
	case cardKindBig:
		w := clampInt(viewW*40/100, 36, 52)
		return min(w, max(20, viewW)), 9
	case cardKindTiny:
		w := clampInt(viewW*21/100, 22, 28)
		return min(w, max(16, viewW)), 5
	default:
		w := clampInt(viewW*28/100, 30, 36)
		return min(w, max(20, viewW)), 6
	}
}

// watchtowerHash gives each card a stable gentle offset so the scatter is
// calm and the same on every draw and every run.
func watchtowerHash(s string) uint64 {
	const (
		offset = 1469598103934665603
		prime  = 1099511628211
	)
	h := uint64(offset)
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime
	}
	return h
}

// watchtowerAnchor is where a card would like to sit on the board: waiting
// cards near the top centre, finished cards below them, and running cards
// out at the quiet edges.
func watchtowerAnchor(row watchtower.Session, c canvasCard, boardW, viewH, waitOrd, waitCount int) (float64, float64) {
	h := watchtowerHash(row.ID)
	jx := int(h%17) - 8     // -8..8
	jy := int((h>>8)%9) - 4 // -4..4
	maxX := float64(max(0, boardW-c.w))
	switch row.State {
	case watchtower.StateWaiting:
		// Waiting cards gather around the top centre. Several waiting
		// cards sit side by side with a calm offset, not stacked.
		offset := 0.0
		if waitCount > 1 {
			offset = (float64(waitOrd) - float64(waitCount-1)/2.0) * float64(c.w+watchtowerCardGapX)
		}
		ax := float64(boardW-c.w)/2 + offset + float64(jx)/2.0
		ay := float64(jy+4) * 0.5
		return clampFloat(ax, 0, maxX), math.Max(0, ay)
	case watchtower.StateRunning, watchtower.StateStarting:
		ax := float64(1 + jx)
		if (h>>16)&1 == 1 {
			ax = float64(boardW - c.w - 2 + jx)
		}
		ay := math.Max(0, float64(viewH)*0.52+float64(jy))
		return clampFloat(ax, 0, maxX), ay
	default:
		ax := float64(boardW)*0.30 + float64(jx*3)
		ay := math.Max(float64(viewH)*0.15, float64(viewH)*0.36+float64(jy))
		return clampFloat(ax, 0, maxX), ay
	}
}

func cardsOverlap(c canvasCard, placed []canvasCard) bool {
	for _, p := range placed {
		if c.x < p.x+p.w+watchtowerCardGapX && p.x < c.x+c.w+watchtowerCardGapX &&
			c.y < p.y+p.h+watchtowerCardGapY && p.y < c.y+c.h+watchtowerCardGapY {
			return true
		}
	}
	return false
}

// layoutWatchtower places every card on a calm, non-overlapping board. When
// the cards fit, the board is the size of the viewport. With many cards the
// board grows in both directions so the screen can pan over it.
func layoutWatchtower(rows []watchtower.Session, viewW, viewH, expanded, expW, expH int) canvasLayout {
	n := len(rows)
	if n == 0 || viewW <= 0 || viewH <= 0 {
		return canvasLayout{}
	}
	cards := make([]canvasCard, n)
	for i, row := range rows {
		kind := cardKindFor(row)
		cw, ch := watchtowerCardSize(kind, viewW)
		if i == expanded {
			kind = cardKindExpanded
			cw, ch = expW, expH
		}
		if i != expanded && cw > viewW {
			cw = viewW
		}
		cards[i] = canvasCard{
			index:    i,
			w:        max(8, cw),
			h:        max(3, ch),
			kind:     kind,
			expanded: i == expanded,
		}
	}

	// A few cards stay on one screen. Many cards get a board wider than
	// one screen so they can be panned in both directions.
	boardW := viewW
	if n > 4 {
		smallW, _ := watchtowerCardSize(cardKindSmall, viewW)
		cols := int(math.Ceil(math.Sqrt(float64(n) * 1.20)))
		if need := cols * (smallW + 4); need > boardW {
			boardW = need
		}
	}

	// Place waiting cards first, then finished ones, then running cards
	// last so they take the quiet space around the edges.
	order := make([]int, 0, n)
	added := make([]bool, n)
	push := func(i int) {
		if i >= 0 && i < n && !added[i] {
			added[i] = true
			order = append(order, i)
		}
	}
	if expanded >= 0 && expanded < n {
		push(expanded)
	}
	for i, row := range rows {
		if row.State == watchtower.StateWaiting {
			push(i)
		}
	}
	for i, row := range rows {
		switch row.State {
		case watchtower.StateDone, watchtower.StateFailed, watchtower.StateStopped, watchtower.StateStarting:
			push(i)
		}
	}
	for i := range rows {
		push(i)
	}

	waitOrd := map[int]int{}
	waitCount := 0
	for i, row := range rows {
		if row.State == watchtower.StateWaiting || i == expanded {
			waitOrd[i] = waitCount
			waitCount++
		}
	}
	placed := make([]canvasCard, 0, n)
	maxBottom, maxRight := 0, 0
	// When a card is open, the other cards re-flow into tidy rows below it
	// so the form and the other cards stay usable together.
	if expanded >= 0 && expanded < n && expW > 0 && expH > 0 {
		c := cards[expanded]
		c.x = max(0, (boardW-c.w)/2)
		c.y = 0
		cards[expanded] = c
		placed = append(placed, c)
		maxBottom = c.y + c.h
		maxRight = c.x + c.w
		x, y, rowH := 0, c.y+c.h+watchtowerCardGapY, 0
		for _, idx := range order {
			if idx == expanded {
				continue
			}
			nc := cards[idx]
			if x > 0 && x+nc.w > boardW {
				x = 0
				y += rowH + watchtowerCardGapY
				rowH = 0
			}
			nc.x, nc.y = x, y
			x += nc.w + watchtowerCardGapX
			rowH = max(rowH, nc.h)
			cards[idx] = nc
			placed = append(placed, nc)
			maxBottom = max(maxBottom, nc.y+nc.h)
			maxRight = max(maxRight, nc.x+nc.w)
		}
		return canvasLayout{
			cards:  cards,
			width:  max(viewW, maxRight),
			height: max(viewH, maxBottom),
		}
	}
	for _, idx := range order {
		c := cards[idx]
		if c.expanded {
			c.x = max(0, (boardW-c.w)/2)
			c.y = 0
			cards[idx] = c
			placed = append(placed, c)
			maxBottom = max(maxBottom, c.y+c.h)
			maxRight = max(maxRight, c.x+c.w)
			continue
		}
		ord := waitOrd[idx]
		ax, ay := watchtowerAnchor(rows[idx], c, boardW, viewH, ord, waitCount)
		maxX := max(0, boardW-c.w)
		maxY := max(maxBottom+c.h+10, viewH+c.h+4)
		startX := clampInt(int(math.Round(ax)), 0, maxX)
		startY := clampInt(int(math.Round(ay)), 0, maxY)

		try := func(x, y int) bool {
			if x < 0 || x > maxX || y < 0 || y > maxY {
				return false
			}
			cand := c
			cand.x, cand.y = x, y
			if cardsOverlap(cand, placed) {
				return false
			}
			c.x, c.y = x, y
			return true
		}

		ok := false
		if try(startX, startY) {
			ok = true
		} else {
			maxR := max(maxX, maxY) + 2
			for r := 1; r <= maxR && !ok; r++ {
				for dx := -r; dx <= r && !ok; dx++ {
					if try(startX+dx, startY-r) || try(startX+dx, startY+r) {
						ok = true
					}
				}
				for dy := -r + 1; dy <= r-1 && !ok; dy++ {
					if try(startX-r, startY+dy) || try(startX+r, startY+dy) {
						ok = true
					}
				}
			}
		}
		if !ok {
			// Last resort: below everything already placed.
			c.x = 0
			c.y = maxBottom + watchtowerCardGapY
		}
		cards[idx] = c
		placed = append(placed, c)
		maxBottom = max(maxBottom, c.y+c.h)
		maxRight = max(maxRight, c.x+c.w)
	}

	return canvasLayout{
		cards:  cards,
		width:  max(viewW, maxRight),
		height: max(viewH, maxBottom),
	}
}

// -- Watchtower layout calls --------------------------------------------

func (w *Watchtower) topLines(width int) []string {
	info := w.summaryText(width)
	lines := []string{w.headerLine(width, info), w.ruleLine(width)}
	if w.err != "" && w.loaded {
		notice := w.stateStyle(watchtower.StateWaiting).Render("account records unavailable: ") +
			w.dimStyle().Render(ansi.Truncate(w.err, max(8, width-32), "…"))
		lines = append(lines, w.padLeft(notice, 1, width))
	}
	if w.notice != "" {
		lines = append(lines, w.padLeft(w.activeStyle(w.com.Styles).Bold(true).Render(w.notice), 1, width))
	}
	return lines
}

func (w *Watchtower) bodyDims() (innerW, bodyH int) {
	innerW = max(1, w.width-2)
	top := 2
	if w.err != "" && w.loaded {
		top++
	}
	if w.notice != "" {
		top++
	}
	bodyH = max(1, w.height-top-1)
	return innerW, bodyH
}

// expandedSize is the open card's footprint. It is wide enough for the form
// and tall enough for the whole question, capped to the screen so the form
// keeps its own scrolling.
func (w *Watchtower) expandedSize(innerW, bodyH int) (int, int) {
	cardW := min(max(36, innerW-2), 86)
	cardW = min(cardW, innerW)
	cardW = max(cardW, min(innerW, 24))
	formH := 8
	if w.form != nil {
		formH = w.form.Height(max(8, cardW-2))
	}
	desired := 2 + 4 + formH + 1
	cardH := max(14, desired)
	maxH := max(8, bodyH-1)
	cardH = min(cardH, maxH)
	cardH = max(cardH, min(11, maxH))
	return cardW, cardH
}

func (w *Watchtower) layoutSignature(innerW, bodyH, expIdx, expW, expH int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%d|%d|%d|%d|%d", innerW, bodyH, expIdx, expW, expH)
	for _, row := range w.snap.Sessions {
		sb.WriteByte('|')
		sb.WriteString(row.ID)
		sb.WriteByte(':')
		sb.WriteString(string(row.State))
	}
	return sb.String()
}

func (w *Watchtower) ensureLayout(innerW, bodyH int) canvasLayout {
	expIdx := -1
	expW, expH := 0, 0
	if w.expanded >= 0 && w.expanded < len(w.snap.Sessions) && w.form != nil {
		expIdx = w.expanded
		expW, expH = w.expandedSize(innerW, bodyH)
	}
	sig := w.layoutSignature(innerW, bodyH, expIdx, expW, expH)
	if sig == w.lastLayoutSig && w.lastViewW == innerW && w.lastViewH == bodyH {
		return w.lastLayout
	}
	layout := layoutWatchtower(w.snap.Sessions, innerW, bodyH, expIdx, expW, expH)
	w.lastLayout = layout
	w.lastLayoutSig = sig
	w.lastViewW, w.lastViewH = innerW, bodyH
	return layout
}

func (w *Watchtower) clampCamera(layout canvasLayout, viewW, viewH int) {
	w.camX = max(0, min(w.camX, max(0, layout.width-viewW)))
	w.camY = max(0, min(w.camY, max(0, layout.height-viewH)))
}

func revealAxis(cam, pos, size, view int) int {
	if view <= 0 {
		return 0
	}
	if size >= view {
		return max(0, pos)
	}
	if pos < cam {
		cam = pos
	}
	if pos+size > cam+view {
		cam = pos + size - view
	}
	return max(0, cam)
}

func (w *Watchtower) focusIndex() int {
	if w.expanded >= 0 && w.expanded < len(w.snap.Sessions) {
		return w.expanded
	}
	return w.selected
}

// currentLayout returns the layout for the current screen size, building it
// if the screen has not been drawn yet.
func (w *Watchtower) currentLayout() (canvasLayout, int, int) {
	innerW, bodyH := w.bodyDims()
	if w.width <= 0 || w.height <= 0 {
		return canvasLayout{}, innerW, bodyH
	}
	return w.ensureLayout(innerW, bodyH), innerW, bodyH
}

// pan moves the viewport over the canvas. It does not move the selection.
func (w *Watchtower) pan(dx, dy int) {
	layout, innerW, bodyH := w.currentLayout()
	if len(layout.cards) == 0 {
		return
	}
	w.clampCamera(layout, innerW, bodyH)
	w.camX += dx
	w.camY += dy
	w.clampCamera(layout, innerW, bodyH)
	w.needReveal = false
}

const (
	dirUp = iota
	dirDown
	dirLeft
	dirRight
)

// moveSelection moves to the nearest card in a direction on the scattered
// canvas. The next draw pans the canvas when the card is past the edge.
func (w *Watchtower) moveSelection(dir int) {
	layout, innerW, bodyH := w.currentLayout()
	if len(layout.cards) == 0 {
		return
	}
	w.clampCamera(layout, innerW, bodyH)
	cur, ok := layout.card(w.selected)
	if !ok {
		cur, ok = layout.cards[0], true
	}
	curCX, curCY := cur.x*2+cur.w, cur.y*2+cur.h
	best := -1
	bestScore := math.MaxFloat64
	for _, p := range layout.cards {
		if p.index == cur.index {
			continue
		}
		cx, cy := p.x*2+p.w, p.y*2+p.h
		dx, dy := cx-curCX, cy-curCY
		primary, secondary := 0, 0
		switch dir {
		case dirUp:
			if dy >= 0 {
				continue
			}
			primary, secondary = -dy, absInt(dx)
		case dirDown:
			if dy <= 0 {
				continue
			}
			primary, secondary = dy, absInt(dx)
		case dirLeft:
			if dx >= 0 {
				continue
			}
			primary, secondary = -dx, absInt(dy)
		case dirRight:
			if dx <= 0 {
				continue
			}
			primary, secondary = dx, absInt(dy)
		}
		score := float64(primary) + float64(secondary)*2.5
		if score < bestScore {
			bestScore = score
			best = p.index
		}
	}
	if best >= 0 {
		w.selectCard(best)
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// panIndicator tells the owner where the viewport sits on a canvas that is
// larger than the screen.
func (w *Watchtower) panIndicator(layout canvasLayout, viewW, viewH int) string {
	if viewW <= 0 || viewH <= 0 || len(layout.cards) == 0 {
		return ""
	}
	pageX, pagesX := watchtowerPage(w.camX, layout.width, viewW)
	pageY, pagesY := watchtowerPage(w.camY, layout.height, viewH)
	if pagesX <= 1 && pagesY <= 1 {
		return ""
	}
	switch {
	case pagesX > 1 && pagesY > 1:
		return fmt.Sprintf("canvas %d/%d ↔ · %d/%d ↕", pageX, pagesX, pageY, pagesY)
	case pagesX > 1:
		return fmt.Sprintf("canvas %d/%d ↔", pageX, pagesX)
	default:
		return fmt.Sprintf("canvas %d/%d ↕", pageY, pagesY)
	}
}

// watchtowerPage maps the camera offset onto a 1-based page number so the
// indicator reads the last page at the far edge of the board.
func watchtowerPage(cam, content, view int) (page, pages int) {
	if view <= 0 || content <= view {
		return 1, 1
	}
	pages = max(1, (content+view-1)/view)
	maxCam := max(0, content-view)
	if maxCam == 0 {
		return 1, 1
	}
	page = int(math.Round(float64(cam)/float64(maxCam)*float64(pages-1))) + 1
	page = clampInt(page, 1, pages)
	return page, pages
}

// Draw implements [Dialog]. It fills the whole terminal and draws the
// Watchtower screen, not a centered dialog box.
func (w *Watchtower) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	w.width = area.Dx()
	w.height = area.Dy()
	if w.width <= 0 || w.height <= 0 {
		return nil
	}
	fill := lipgloss.NewStyle().
		Width(w.width).
		Height(w.height).
		Background(w.com.Styles.Background)
	uv.NewStyledString(fill.Render("")).Draw(scr, area)
	if w.detail {
		w.drawDetail(scr, area)
		return nil
	}
	return w.drawCanvas(scr, area)
}

func drawWatchtowerLine(scr uv.Screen, area uv.Rectangle, y int, width int, line string) {
	if y < area.Min.Y || y >= area.Max.Y {
		return
	}
	uv.NewStyledString(fitWidth(line, area.Dx())).Draw(scr, image.Rect(area.Min.X, y, area.Max.X, y+1))
}

func (w *Watchtower) drawDetail(scr uv.Screen, area uv.Rectangle) {
	lines := w.detailLines(area.Dx())
	for i, line := range lines {
		if i >= area.Dy() {
			break
		}
		drawWatchtowerLine(scr, area, area.Min.Y+i, area.Dx(), line)
	}
}

func (w *Watchtower) drawCanvas(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	width, height := area.Dx(), area.Dy()
	top := w.topLines(width)
	for i, line := range top {
		drawWatchtowerLine(scr, area, area.Min.Y+i, width, line)
	}
	innerW := max(1, width-2)
	bodyTopY := area.Min.Y + len(top)
	bodyH := max(1, height-len(top)-1)
	bodyClip := image.Rect(area.Min.X, bodyTopY, area.Max.X, bodyTopY+bodyH)

	if len(w.snap.Sessions) == 0 {
		empty := w.emptyBody(innerW, bodyH)
		for i, line := range empty {
			if i >= bodyH {
				break
			}
			drawWatchtowerLine(scr, area, bodyTopY+i, width, " "+line)
		}
		w.drawFooter(scr, area, width, "")
		return nil
	}

	layout := w.ensureLayout(innerW, bodyH)
	w.clampCamera(layout, innerW, bodyH)
	if w.needReveal {
		if p, ok := layout.card(w.focusIndex()); ok {
			w.camX = revealAxis(w.camX, p.x, p.w, innerW)
			w.camY = revealAxis(w.camY, p.y, p.h, bodyH)
			w.clampCamera(layout, innerW, bodyH)
		}
		w.needReveal = false
	}

	// Draw every card. Cards partly past an edge are cropped instead of
	// being allowed to paint over the header or the footer.
	var expanded *canvasCard
	for _, p := range layout.cards {
		if p.expanded {
			p := p
			expanded = &p
			continue
		}
		if p.index < 0 || p.index >= len(w.snap.Sessions) {
			continue
		}
		row := w.snap.Sessions[p.index]
		selected := p.index == w.selected && w.expanded < 0
		block := w.renderCardBlock(row, p, selected)
		x0 := area.Min.X + 1 + p.x - w.camX
		y0 := bodyTopY + p.y - w.camY
		drawCardBlock(scr, block, x0, y0, p.w, p.h, bodyClip)
	}
	var cursor *tea.Cursor
	if expanded != nil && expanded.index >= 0 && expanded.index < len(w.snap.Sessions) && w.form != nil {
		row := w.snap.Sessions[expanded.index]
		block := w.renderCardBlock(row, *expanded, true)
		x0 := area.Min.X + 1 + expanded.x - w.camX
		y0 := bodyTopY + expanded.y - w.camY
		drawCardBlock(scr, block, x0, y0, expanded.w, expanded.h, bodyClip)
		formX := x0 + 1
		formY := y0 + 5
		formW := max(6, expanded.w-2)
		formH := max(1, expanded.h-7)
		formArea := image.Rect(formX, formY, formX+formW, formY+formH)
		formArea = formArea.Intersect(bodyClip)
		if formArea.Dx() > 0 && formArea.Dy() > 0 {
			cursor = w.form.Draw(scr, formArea)
			if cursor != nil {
				cursor.X += formArea.Min.X
				cursor.Y += formArea.Min.Y
			}
		}
	}
	w.drawFooter(scr, area, width, w.panIndicator(layout, innerW, bodyH))
	return cursor
}

func (w *Watchtower) drawFooter(scr uv.Screen, area uv.Rectangle, width int, indicator string) {
	footer := renderDialogHelp(w.com.Styles, &w.help, w, width)
	if indicator != "" {
		ind := w.dimStyle().Render(indicator)
		helpWidth := max(10, width-lipgloss.Width(ind)-2)
		help := renderDialogHelp(w.com.Styles, &w.help, w, helpWidth)
		footer = ind + "  " + help
	}
	drawWatchtowerLine(scr, area, area.Max.Y-1, width, footer)
}

func drawCardBlock(scr uv.Screen, block []string, x0, y0, w, h int, clip image.Rectangle) {
	if w <= 0 || h <= 0 || len(block) == 0 {
		return
	}
	vis := image.Rect(x0, y0, x0+w, y0+h).Intersect(clip)
	if vis.Empty() {
		return
	}
	top := vis.Min.Y - y0
	bottom := vis.Max.Y - y0
	left := vis.Min.X - x0
	right := vis.Max.X - x0
	cropped := make([]string, 0, vis.Dy())
	for i := top; i < bottom; i++ {
		if i < len(block) {
			cropped = append(cropped, ansi.Cut(block[i], left, right))
		} else {
			cropped = append(cropped, "")
		}
	}
	for len(cropped) < vis.Dy() {
		cropped = append(cropped, "")
	}
	uv.NewStyledString(strings.Join(cropped, "\n")).Draw(scr, vis)
}

// -- Card rendering ------------------------------------------------------

type watchtowerBorder struct {
	tl, tr, bl, br, h, v string
}

var (
	roundedBorder = watchtowerBorder{"╭", "╮", "╰", "╯", "─", "│"}
	doubleBorder  = watchtowerBorder{"╔", "╗", "╚", "╝", "═", "║"}
)

func boxBlock(content []string, w, h int, border watchtowerBorder, color color.Color, bold bool) []string {
	if w < 2 || h < 2 {
		return nil
	}
	bs := lipgloss.NewStyle().Foreground(color)
	if bold {
		bs = bs.Bold(true)
	}
	innerW := w - 2
	lines := make([]string, 0, h)
	lines = append(lines, bs.Render(border.tl+strings.Repeat(border.h, innerW)+border.tr))
	for i := 0; i < h-2; i++ {
		line := ""
		if i < len(content) {
			line = content[i]
		}
		line = fitWidth(line, innerW)
		lines = append(lines, bs.Render(border.v)+line+bs.Render(border.v))
	}
	lines = append(lines, bs.Render(border.bl+strings.Repeat(border.h, innerW)+border.br))
	return lines
}

func (w *Watchtower) renderCardBlock(row watchtower.Session, p canvasCard, selected bool) []string {
	if p.kind == cardKindExpanded {
		return w.expandedBlock(row, p)
	}
	border := roundedBorder
	borderColor := w.stateColor(row.State)
	boldBorder := row.State == watchtower.StateWaiting || row.State == watchtower.StateDone
	if selected {
		border = doubleBorder
		borderColor = w.com.Styles.Dialog.TitleGradFromColor
		boldBorder = true
	}
	cw := max(4, p.w-2)
	var content []string
	switch p.kind {
	case cardKindBig:
		content = w.bigCardContent(row, cw)
	case cardKindTiny:
		content = w.tinyCardContent(row, cw)
	default:
		content = w.smallCardContent(row, cw)
	}
	return boxBlock(content, p.w, p.h, border, borderColor, boldBorder)
}

func (w *Watchtower) expandedBlock(row watchtower.Session, p canvasCard) []string {
	innerW := max(4, p.w-2)
	innerH := max(1, p.h-2)
	content := make([]string, innerH)
	content[0] = w.cardHead(row, innerW)
	if innerH > 1 {
		content[1] = w.activeStyle(w.com.Styles).Bold(true).Render(ansi.Truncate(firstText(row.Title, "Untitled Session"), innerW, "…"))
	}
	if innerH > 2 {
		content[2] = w.dimStyle().Render(ansi.Truncate(w.placeLine(row), innerW, "…"))
	}
	content[innerH-1] = w.dimStyle().Render(ansi.Truncate("esc closes the card · answers go straight to the agent", innerW, "…"))
	return boxBlock(content, p.w, p.h, doubleBorder, w.stateColor(row.State), true)
}

func (w *Watchtower) bigCardContent(row watchtower.Session, cw int) []string {
	title := w.activeStyle(w.com.Styles).Bold(true).Render(ansi.Truncate(firstText(row.Title, "Untitled Session"), cw, "…"))
	return []string{
		w.cardHead(row, cw),
		title,
		w.dimStyle().Render(ansi.Truncate(w.projectLine(row), cw, "…")),
		w.dimStyle().Render(ansi.Truncate(w.placeLine(row), cw, "…")),
		w.waitingQuestionLine(row, cw),
		w.waitingHintLine(row, cw),
		w.dimStyle().Render(ansi.Truncate(w.helpersLine(row), cw, "…")),
	}
}

func (w *Watchtower) waitingQuestionLine(row watchtower.Session, cw int) string {
	if row.Question != nil && len(row.Question.Questions) > 0 {
		text := strings.Join(strings.Fields(row.Question.Questions[0].Text), " ")
		if len(row.Question.Questions) > 1 {
			text += fmt.Sprintf(" (+%d more)", len(row.Question.Questions)-1)
		}
		return w.stateStyle(watchtower.StateWaiting).Render("? ") +
			w.activeStyle(w.com.Styles).Bold(true).Render(ansi.Truncate(text, max(4, cw-2), "…"))
	}
	return w.cardActivity(row, cw)
}

func (w *Watchtower) waitingHintLine(row watchtower.Session, cw int) string {
	if row.Question != nil {
		return w.stateStyle(watchtower.StateWaiting).Render(ansi.Truncate("enter to answer here", cw, "…"))
	}
	if row.ThreadID != "" {
		return w.stateStyle(watchtower.StateWaiting).Render(ansi.Truncate("enter to open live view", cw, "…"))
	}
	return w.dimStyle().Render(ansi.Truncate("waiting for details", cw, "…"))
}

func (w *Watchtower) smallCardContent(row watchtower.Session, cw int) []string {
	title := w.activeStyle(w.com.Styles).Render(ansi.Truncate(firstText(row.Title, "Untitled Session"), cw, "…"))
	if row.State == watchtower.StateDone || row.State == watchtower.StateFailed {
		title = w.activeStyle(w.com.Styles).Bold(true).Render(ansi.Truncate(firstText(row.Title, "Untitled Session"), cw, "…"))
	}
	return []string{
		w.cardHead(row, cw),
		title,
		w.cardResult(row, cw),
		w.dimStyle().Render(ansi.Truncate(w.placeLine(row), cw, "…")),
	}
}

func (w *Watchtower) tinyCardContent(row watchtower.Session, cw int) []string {
	return []string{
		w.cardHead(row, cw),
		w.dimStyle().Render(ansi.Truncate(firstText(row.Title, "Untitled Session"), cw, "…")),
		w.cardActivity(row, cw),
	}
}

// cardResult shows the newest data line for a finished card. When there is
// no result on the account it stays blank rather than inventing one.
func (w *Watchtower) cardResult(row watchtower.Session, cw int) string {
	text := newestText(row)
	if text == "" {
		return ""
	}
	prefix := "→ "
	glyph := w.stateStyle(row.State).Render(prefix)
	textStyle := w.activeStyle(w.com.Styles)
	if row.State == watchtower.StateStopped || row.State == watchtower.StateStarting {
		textStyle = w.dimStyle()
	}
	return glyph + textStyle.Render(ansi.Truncate(text, max(4, cw-2), "…"))
}

func newestText(row watchtower.Session) string {
	for _, event := range row.Recent {
		if event.Kind == "helper" {
			continue
		}
		if strings.TrimSpace(event.Text) != "" {
			return event.Text
		}
	}
	return ""
}

// -- Shared header/footer helpers ---------------------------------------

// headerLine is the title, live summary and the auto-refresh indicator.
func (w *Watchtower) headerLine(width int, titleInfo string) string {
	t := w.com.Styles
	title := w.titleStyle().Render("Watchtower")
	if titleInfo != "" {
		title += "  " + titleInfo
	}
	live := lipgloss.NewStyle().Foreground(t.ANSI[2]).Render(styles.ToolPending) +
		w.dimStyle().Render(" live · updated "+ago(w.lastRefresh))
	return w.leftRight(title, live, width)
}

func (w *Watchtower) summaryText(width int) string {
	counts := map[watchtower.State]int{}
	for _, row := range w.snap.Sessions {
		counts[row.State]++
	}
	sep := w.dimStyle().Render(" · ")
	var parts []string
	if n := counts[watchtower.StateRunning]; n > 0 {
		parts = append(parts, w.stateStyle(watchtower.StateRunning).Render(countText(n, "running")))
	}
	if n := counts[watchtower.StateWaiting]; n > 0 {
		parts = append(parts, w.stateStyle(watchtower.StateWaiting).Render(countText(n, "waiting on you")))
	}
	if n := counts[watchtower.StateStarting]; n > 0 {
		parts = append(parts, w.dimStyle().Render(countText(n, "starting")))
	}
	if n := counts[watchtower.StateDone]; n > 0 {
		parts = append(parts, w.stateStyle(watchtower.StateDone).Render(countText(n, "to read")))
	}
	if n := counts[watchtower.StateFailed]; n > 0 {
		parts = append(parts, w.stateStyle(watchtower.StateFailed).Render(countText(n, "failed")))
	}
	if n := counts[watchtower.StateStopped]; n > 0 {
		parts = append(parts, w.dimStyle().Render(countText(n, "stopped")))
	}
	if len(parts) == 0 {
		return ""
	}
	line := strings.Join(parts, sep)
	if lipgloss.Width(line) > max(0, width/2) {
		return ""
	}
	return line
}

func (w *Watchtower) ruleLine(width int) string {
	line := strings.Repeat("─", max(0, width-2))
	return w.dimStyle().Render(" " + ansi.Truncate(line, max(0, width-2), ""))
}

func (w *Watchtower) emptyBody(width, bodyH int) []string {
	msg := "Nothing is running right now."
	sub := "Agents that are running, waiting on you, or finished and not yet read will appear here."
	if !w.loaded {
		msg = "Reading your agents…"
		sub = "This screen updates by itself."
	} else if !w.snap.SignedIn {
		sub = "This machine only. Sign in to see cloud and other-machine agents too."
	}
	lines := []string{w.titleStyle().Render(msg)}
	for _, l := range wrapPlain(sub, max(20, min(72, width-8))) {
		lines = append(lines, w.dimStyle().Render(l))
	}
	top := max(1, (bodyH-len(lines))/2)
	body := make([]string, 0, bodyH)
	for i := 0; i < top && len(body) < bodyH; i++ {
		body = append(body, "")
	}
	for _, line := range lines {
		if len(body) >= bodyH {
			break
		}
		if lipgloss.Width(line) > width-4 {
			line = ansi.Truncate(line, max(8, width-4), "…")
		}
		pad := max(0, (width-lipgloss.Width(line))/2)
		body = append(body, strings.Repeat(" ", pad)+line)
	}
	return body
}

func (w *Watchtower) cardHead(row watchtower.Session, cw int) string {
	label := stateLabel(row.State)
	glyph := w.stateGlyph(row.State)
	left := glyph + " " + w.stateStyle(row.State).Render(label)
	if !row.Active() && !row.Seen {
		left += " " + w.stateStyle(row.State).Render("unread")
	}
	age := w.ageText(row)
	return w.leftRight(left, w.dimStyle().Render(age), cw)
}

func stateLabel(state watchtower.State) string {
	switch state {
	case watchtower.StateRunning:
		return "RUNNING"
	case watchtower.StateWaiting:
		return "WAITING ON YOU"
	case watchtower.StateStarting:
		return "STARTING"
	case watchtower.StateDone:
		return "DONE"
	case watchtower.StateFailed:
		return "FAILED"
	case watchtower.StateStopped:
		return "STOPPED"
	}
	return strings.ToUpper(string(state))
}

// ageText says how long an active agent has been going, or when a
// finished one ended.
func (w *Watchtower) ageText(row watchtower.Session) string {
	now := time.Now()
	if row.Active() {
		start := row.StartedAt
		if start.IsZero() {
			start = row.LastActivity
		}
		if start.IsZero() {
			return ""
		}
		d := now.Sub(start)
		if d < 0 {
			d = 0
		}
		return duration(d)
	}
	ended := row.EndedAt
	if ended.IsZero() {
		ended = row.LastActivity
	}
	if ended.IsZero() {
		return ""
	}
	return "ended " + agoShort(ended)
}

// agoShort keeps the age small enough to fit a compact card head.
func agoShort(t time.Time) string {
	d := time.Since(t)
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
	default:
		return humanize.Time(t)
	}
}

func duration(d time.Duration) string {
	d = d.Truncate(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
}

func (w *Watchtower) projectLine(row watchtower.Session) string {
	if row.Project != "" {
		project := strings.TrimPrefix(row.Project, "https://")
		if i := strings.Index(project, "github.com/"); i >= 0 {
			return strings.TrimPrefix(project[i:], "github.com/")
		}
		return project
	}
	if row.ThreadID != "" {
		return "thread " + shortID(row.ThreadID)
	}
	return ""
}

func (w *Watchtower) placeLine(row watchtower.Session) string {
	place := row.Machine
	switch {
	case row.Source == "cloud":
		place = "cloud"
	case row.OnThisMachine() || row.Machine == w.snap.Machine:
		place = "this machine"
	case row.Machine != "":
		place = "machine " + row.Machine
	default:
		place = row.Source
	}
	parts := []string{}
	if place != "" {
		parts = append(parts, place)
	}
	if row.Model != "" {
		parts = append(parts, row.Model)
	}
	return strings.Join(parts, " · ")
}

// cardActivity shows what the agent is doing now, or the newest result
// line once it has finished.
func (w *Watchtower) cardActivity(row watchtower.Session, cw int) string {
	text := newestText(row)
	if text == "" {
		text = row.Prompt
	}
	if text == "" {
		if row.Active() {
			text = "waiting for its first prompt"
		} else {
			text = "no result on the account yet"
		}
	}
	prefix := "▸ "
	if !row.Active() {
		prefix = "→ "
	}
	glyph := w.stateStyle(row.State).Render(prefix)
	textStyle := w.activeStyle(w.com.Styles)
	if row.Active() {
		textStyle = w.dimStyle()
	}
	return glyph + textStyle.Render(ansi.Truncate(text, max(4, cw-2), "…"))
}

func (w *Watchtower) helpersLine(row watchtower.Session) string {
	if len(row.Helpers) == 0 {
		return ""
	}
	parts := make([]string, 0, watchtowerMaxHelpers+1)
	for i, helper := range row.Helpers {
		if i >= watchtowerMaxHelpers {
			parts = append(parts, fmt.Sprintf("+%d", len(row.Helpers)-i))
			break
		}
		name := firstText(helper.Name, "helper")
		parts = append(parts, name+" "+string(helper.State))
	}
	return "helpers: " + strings.Join(parts, " · ")
}

// detailLines draws the live view of a cloud (or other-machine) thread:
// the state the hub reports, the pending question, the transcript and the
// in-place prompt input.
func (w *Watchtower) detailLines(width int) []string {
	row := w.detailRow
	info := w.stateGlyph(row.State) + " " + w.stateStyle(row.State).Render(stateLabel(row.State))
	var lines []string
	lines = append(lines, w.headerLine(width, info))

	metaParts := []string{w.placeLine(row)}
	if row.ThreadID != "" {
		switch {
		case row.Live && row.Attached:
			metaParts = append(metaParts, "live", "runner attached")
		case row.Live:
			metaParts = append(metaParts, "live", "runner not attached")
		default:
			metaParts = append(metaParts, "no live run")
		}
	} else {
		metaParts = append(metaParts, "read-only")
	}
	if len(row.Queued) > 0 {
		metaParts = append(metaParts, fmt.Sprintf("%d queued", len(row.Queued)))
	}
	if row.ThreadID != "" {
		metaParts = append(metaParts, "live view")
	} else {
		metaParts = append(metaParts, "can't act from here")
	}
	meta := strings.Join(metaParts, " · ")
	lines = append(lines, w.dimStyle().Render(" "+ansi.Truncate(firstText(row.Title, "Untitled Session")+" · "+meta, max(8, width-2), "…")))
	lines = append(lines, w.ruleLine(width))

	if w.notice != "" {
		lines = append(lines, w.padLeft(w.activeStyle(w.com.Styles).Bold(true).Render(w.notice), 1, width))
	}
	if w.streamErr != "" {
		lines = append(lines, w.padLeft(w.stateStyle(watchtower.StateWaiting).Render("live stream: ")+
			w.dimStyle().Render(ansi.Truncate(w.streamErr, max(8, width-20), "…")), 1, width))
	}

	// The pending question sits right above the transcript, with the same
	// inline form local cards use.
	if row.ThreadID != "" {
		switch {
		case row.Question != nil && len(row.Question.Questions) > 0:
			q := oneLineText(row.Question.Questions[0].Text)
			lines = append(lines, " ", w.padLeft(w.stateStyle(watchtower.StateWaiting).Render("? ")+
				w.activeStyle(w.com.Styles).Bold(true).Render(ansi.Truncate(q, max(8, width-6), "…")), 1, width))
			lines = append(lines, w.padLeft(w.stateStyle(watchtower.StateWaiting).Render("enter to answer here"), 1, width))
		case row.State == watchtower.StateWaiting:
			lines = append(lines, w.padLeft(w.stateStyle(watchtower.StateWaiting).Render("Waiting for the cloud agent's question…"), 1, width))
		}
	}
	if w.promptOpen {
		lines = append(lines, w.padLeft(w.stateStyle(watchtower.StateRunning).Render("> ")+
			w.activeStyle(w.com.Styles).Render(ansi.Truncate(w.promptText, max(8, width-8), "…"))+
			w.dimStyle().Render("█"), 1, width))
		lines = append(lines, w.padLeft(w.dimStyle().Render("enter sends · it queues if the run is busy · esc cancels"), 1, width))
	}
	if len(row.Queued) > 0 {
		lines = append(lines, w.padLeft(w.dimStyle().Render(ansi.Truncate("queued: "+oneLineText(strings.Join(row.Queued, " · ")), max(8, width-4), "…")), 1, width))
	}

	footer := renderDialogHelp(w.com.Styles, &w.help, w, width)
	bodyH := max(1, w.height-len(lines)-1)
	transcript := w.transcriptLines(row, width-2)
	maxScroll := max(0, len(transcript)-bodyH)
	w.detailScroll = max(0, min(w.detailScroll, maxScroll))
	end := min(len(transcript), w.detailScroll+bodyH)
	if end > w.detailScroll {
		for _, line := range transcript[w.detailScroll:end] {
			lines = append(lines, " "+line)
		}
	}
	if len(transcript) == 0 {
		lines = append(lines, " "+w.dimStyle().Render("No transcript on the account yet. Updates will appear here live."))
	}
	for len(lines) < w.height-1 {
		lines = append(lines, "")
	}
	lines = append(lines, footer)
	return lines
}

func oneLineText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func (w *Watchtower) detailPage() int {
	return max(1, w.height-8)
}

func (w *Watchtower) transcriptLines(row watchtower.Session, width int) []string {
	if width <= 0 {
		return nil
	}
	events := make([]watchtower.Event, len(row.Recent))
	copy(events, row.Recent)
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	if len(events) > watchtowerTranscript {
		events = events[len(events)-watchtowerTranscript:]
	}
	var lines []string
	for _, event := range events {
		who := "agent"
		style := w.activeStyle(w.com.Styles)
		switch {
		case event.Role == "user":
			who = "you"
			style = w.titleStyle()
		case event.Role == "assistant" || event.Role == "":
			who = "agent"
		}
		if event.Kind == "helper" {
			who = "helper"
			style = w.dimStyle()
		}
		prefix := ""
		if !event.At.IsZero() {
			prefix = event.At.Format("15:04") + " "
		}
		label := w.dimStyle().Render(prefix + who + ": ")
		labelW := lipgloss.Width(label)
		wrapped := wrapPlain(strings.TrimSpace(event.Text), max(8, width-labelW))
		if len(wrapped) == 0 {
			continue
		}
		for i, part := range wrapped {
			if i == 0 {
				lines = append(lines, label+style.Render(part))
			} else {
				lines = append(lines, strings.Repeat(" ", labelW)+style.Render(part))
			}
		}
		lines = append(lines, "")
	}
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func (w *Watchtower) titleStyle() lipgloss.Style {
	return w.com.Styles.Dialog.TitleText.Bold(true)
}

func (w *Watchtower) activeStyle(t *styles.Styles) lipgloss.Style {
	return t.Dialog.NormalItem.Padding(0)
}

func (w *Watchtower) dimStyle() lipgloss.Style {
	return w.com.Styles.Dialog.SecondaryText.Padding(0)
}

func (w *Watchtower) stateColor(state watchtower.State) color.Color {
	t := w.com.Styles
	switch state {
	case watchtower.StateRunning:
		return t.ANSI[8]
	case watchtower.StateStarting:
		return t.Dialog.TitleGradFromColor
	case watchtower.StateWaiting:
		return t.ANSI[3]
	case watchtower.StateFailed:
		return t.Dialog.TitleError.GetForeground()
	case watchtower.StateDone:
		return t.ANSI[2]
	case watchtower.StateStopped:
		return t.ANSI[8]
	}
	return t.ANSI[8]
}

func (w *Watchtower) stateStyle(state watchtower.State) lipgloss.Style {
	bold := state == watchtower.StateWaiting || state == watchtower.StateFailed || state == watchtower.StateDone
	return w.activeStyle(w.com.Styles).Foreground(w.stateColor(state)).Bold(bold)
}

func (w *Watchtower) stateGlyph(state watchtower.State) string {
	glyphs := map[watchtower.State]string{
		watchtower.StateRunning:  watchtowerSpinnerFrames[w.tickFrame%len(watchtowerSpinnerFrames)],
		watchtower.StateWaiting:  styles.RadioOff,
		watchtower.StateStarting: styles.TodoPendingIcon,
		watchtower.StateDone:     styles.ToolSuccess,
		watchtower.StateFailed:   styles.ToolError,
		watchtower.StateStopped:  "–",
	}
	glyph := glyphs[state]
	if glyph == "" {
		glyph = "·"
	}
	return w.stateStyle(state).Render(glyph)
}

// ShortHelp implements [help.KeyMap].
func (w *Watchtower) ShortHelp() []key.Binding {
	if w.detail {
		if w.promptOpen {
			return []key.Binding{w.keyMap.Send, w.keyMap.Back}
		}
		bindings := []key.Binding{}
		if w.detailRow.ThreadID != "" && w.detailRow.Question != nil {
			bindings = append(bindings, w.keyMap.Open)
		}
		if w.detailRow.ThreadID != "" {
			bindings = append(bindings, w.keyMap.Prompt, w.keyMap.Stop)
		}
		bindings = append(bindings, w.keyMap.Scroll, w.keyMap.Back, w.keyMap.Quit)
		return bindings
	}
	if w.expanded >= 0 && w.form != nil {
		bindings := append([]key.Binding(nil), w.form.ShortHelp()...)
		for i, b := range bindings {
			if b.Help().Key == "esc" {
				bindings[i] = escKey("close card")
			}
		}
		return bindings
	}
	return []key.Binding{w.keyMap.Open, w.keyMap.Move, w.keyMap.Pan, w.keyMap.Close, w.keyMap.Quit}
}

// FullHelp implements [help.KeyMap].
func (w *Watchtower) FullHelp() [][]key.Binding {
	return [][]key.Binding{w.ShortHelp()}
}

// leftRight puts one styled string at each edge of a fixed width line.
func (w *Watchtower) leftRight(left, right string, width int) string {
	lw, rw := lipgloss.Width(left), lipgloss.Width(right)
	if lw+rw+1 > width && rw < width {
		left = ansi.Truncate(left, max(0, width-rw-1), "…")
		lw = lipgloss.Width(left)
	}
	if rw >= width {
		right = ""
		rw = 0
	}
	gap := max(1, width-lw-rw)
	return left + strings.Repeat(" ", gap) + right
}

func (w *Watchtower) padLeft(text string, n, width int) string {
	if n <= 0 {
		return fitWidth(text, width)
	}
	return fitWidth(strings.Repeat(" ", n)+text, width)
}

// fitWidth truncates a styled line to width and pads it with spaces.
func fitWidth(line string, width int) string {
	if width <= 0 {
		return ""
	}
	line = ansi.Truncate(line, width, "")
	if pad := width - lipgloss.Width(line); pad > 0 {
		line += strings.Repeat(" ", pad)
	}
	return line
}

// wrapPlain word-wraps plain text to a column width.
func wrapPlain(text string, width int) []string {
	if width <= 0 {
		return nil
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil
	}
	var out []string
	line := ""
	for _, word := range words {
		for lipgloss.Width(word) > width {
			r := []rune(word)
			cut := len(r)
			for cut > 0 && lipgloss.Width(string(r[:cut])) > width {
				cut--
			}
			if cut == 0 {
				cut = 1
			}
			if line != "" {
				out = append(out, line)
				line = ""
			}
			out = append(out, string(r[:cut]))
			word = string(r[cut:])
		}
		if line == "" {
			line = word
		} else if lipgloss.Width(line)+1+lipgloss.Width(word) <= width {
			line += " " + word
		} else {
			out = append(out, line)
			line = word
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

func countText(n int, label string) string {
	return fmt.Sprintf("%d %s", n, label)
}

func firstText(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// ago renders how long ago an event happened, in the same words the
// session list uses.
func ago(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	if time.Since(t) < time.Second {
		return "just now"
	}
	return humanize.Time(t)
}
