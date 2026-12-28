package model

// Cloud threads opened from the account hub are shown in the normal chat
// view. The local session is the view onto the hub thread: messages come
// from the thread records, live updates from the hub SSE stream, prompts,
// answers, and cancels go through the hub's permission-checked routes, and
// action events say who did what. There is no return path to the laptop.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/question"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/charmbracelet/crush/internal/ui/chat"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/ui/util"
	"github.com/charmbracelet/crush/internal/watchtower"
)

// cloudThreadWorkspace is the workspace capability behind hub-backed
// cloud threads in the normal chat view. AppWorkspace implements it.
type cloudThreadWorkspace interface {
	OpenCloudThread(ctx context.Context, threadID, title string) (session.Session, error)
	CloudThreadState(ctx context.Context, threadID string) (cloud.HubState, error)
	CloudThreadPrompt(ctx context.Context, sessionID, threadID, prompt string) (cloud.HubActionResult, error)
	CloudThreadAnswer(ctx context.Context, threadID, runID string, payload map[string]any) (cloud.HubActionResult, error)
	CloudThreadCancel(ctx context.Context, threadID string) (cloud.HubActionResult, error)
	CloudThreadSync(ctx context.Context, sessionID, threadID string) (int, error)
	CloudThreadApplyFrame(ctx context.Context, sessionID string, data json.RawMessage) (bool, error)
	CloudThreadFinish(sessionID, state, errText string)
	CloudThreadSnapshot(ctx context.Context, threadID string, events int) (threads.Snapshot, error)
	CloudThreadStream(threadID, runID string) *cloud.HubStream
	LocalDeviceID() string
}

func (m *UI) hubCloud() cloudThreadWorkspace {
	if m.com == nil || m.com.Workspace == nil {
		return nil
	}
	ws, _ := m.com.Workspace.(cloudThreadWorkspace)
	return ws
}

// hubThreadFor returns the account thread a session is viewing through the
// hub, or empty when the session is local (or uses the old relay path).
func (m *UI) hubThreadFor(sessionID string) string {
	if m.hubThreads == nil || sessionID == "" {
		return ""
	}
	return m.hubThreads[sessionID]
}

// hubModeFor reports whether the session is a hub-backed cloud thread.
func (m *UI) hubModeFor(sessionID string) bool {
	return m.hubThreadFor(sessionID) != ""
}

// hubStreamState is the one live hub stream the chat view keeps open for
// the session it shows.
type hubStreamState struct {
	sessionID string
	threadID  string
	stream    *cloud.HubStream
	ctx       context.Context
	cancel    context.CancelFunc
	seq       uint64
}

type hubOpenedMsg struct {
	sessionID string
	threadID  string
	err       error
}

type hubStateMsg struct {
	sessionID string
	threadID  string
	state     cloud.HubState
	err       error
}

type hubStreamMsg struct {
	sessionID string
	threadID  string
	seq       uint64
	event     cloud.HubStreamEvent
	err       error
	frameErr  error
}

type hubReconnectMsg struct {
	sessionID string
	seq       uint64
}

type hubActionMsg struct {
	kind      string
	sessionID string
	threadID  string
	label     string
	res       cloud.HubActionResult
	err       error
}

type hubActionLine struct {
	sequence int64
	text     string
}

type hubSyncedMsg struct {
	sessionID string
	threadID  string
	role      string
	actions   []hubActionLine
	err       error
}

// openCloudThread opens a hub thread by id in a normal chat session.
func (m *UI) openCloudThread(threadID, title string) tea.Cmd {
	ws := m.hubCloud()
	if ws == nil {
		return util.ReportError(errors.New("Cloud threads need a local workspace (unavailable in client/server mode)"))
	}
	return func() tea.Msg {
		sess, err := ws.OpenCloudThread(context.Background(), threadID, title)
		return hubOpenedMsg{sessionID: sess.ID, threadID: threadID, err: err}
	}
}

// startHubThread stops any previous stream and opens the live stream and
// state for the thread the chat now shows.
func (m *UI) startHubThread(sessionID, threadID string) tea.Cmd {
	m.stopHubStream()
	m.clearHubQuestionState()
	ws := m.hubCloud()
	if ws == nil || sessionID == "" || threadID == "" {
		return nil
	}
	stream := ws.CloudThreadStream(threadID, "")
	if stream == nil {
		return tea.Batch(
			m.hubRefreshCmd(sessionID, threadID),
			util.ReportWarn("Cloud threads need a GenLabs sign-in to stream live: run `star login`, or set DECA_API_KEY"),
		)
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.hubStream.seq++
	st := &m.hubStream
	st.sessionID = sessionID
	st.threadID = threadID
	st.stream = stream
	st.ctx = ctx
	st.cancel = cancel
	return tea.Batch(m.hubStreamStepCmd(st), m.hubRefreshCmd(sessionID, threadID), m.hubSyncCmd(sessionID, threadID))
}

// stopHubStream closes the live stream and makes any in-flight read result
// stale by bumping the sequence.
func (m *UI) stopHubStream() {
	m.hubStream.seq++
	if m.hubStream.cancel != nil {
		m.hubStream.cancel()
	}
	if m.hubStream.stream != nil {
		m.hubStream.stream.Close()
	}
	m.hubStream.sessionID = ""
	m.hubStream.threadID = ""
	m.hubStream.stream = nil
	m.hubStream.ctx = nil
	m.hubStream.cancel = nil
}

// hubStreamStepCmd reads one SSE frame and, for ACP frames, applies it to
// the local transcript in the same goroutine so order is preserved.
func (m *UI) hubStreamStepCmd(st *hubStreamState) tea.Cmd {
	if st == nil || st.stream == nil || st.ctx == nil {
		return nil
	}
	ws := m.hubCloud()
	stream, ctx := st.stream, st.ctx
	sessionID, threadID, seq := st.sessionID, st.threadID, st.seq
	return func() tea.Msg {
		ev, err := stream.Next(ctx)
		msg := hubStreamMsg{sessionID: sessionID, threadID: threadID, seq: seq, event: ev, err: err}
		if err == nil && ws != nil && isHubACPFrame(ev) {
			_, msg.frameErr = ws.CloudThreadApplyFrame(ctx, sessionID, ev.Data)
		}
		return msg
	}
}

func isHubACPFrame(ev cloud.HubStreamEvent) bool {
	if strings.EqualFold(ev.Event, "acp") {
		return true
	}
	data := bytes.TrimSpace(ev.Data)
	return bytes.HasPrefix(data, []byte(`{"jsonrpc"`))
}

func (m *UI) hubRefreshCmd(sessionID, threadID string) tea.Cmd {
	ws := m.hubCloud()
	if ws == nil || threadID == "" {
		return nil
	}
	return func() tea.Msg {
		state, err := ws.CloudThreadState(context.Background(), threadID)
		return hubStateMsg{sessionID: sessionID, threadID: threadID, state: state, err: err}
	}
}

// hubSyncCmd imports any new account events and reads action events for
// attribution.
func (m *UI) hubSyncCmd(sessionID, threadID string) tea.Cmd {
	ws := m.hubCloud()
	if ws == nil || threadID == "" {
		return nil
	}
	return func() tea.Msg {
		ctx := context.Background()
		_, _ = ws.CloudThreadSync(ctx, sessionID, threadID)
		snap, err := ws.CloudThreadSnapshot(ctx, threadID, 30)
		msg := hubSyncedMsg{sessionID: sessionID, threadID: threadID, err: err}
		if err != nil {
			return msg
		}
		msg.role = snap.Role
		for _, ev := range snap.Events {
			if ev.Kind != threads.EventKindAction && ev.Kind != "action" && ev.Kind != "comment" {
				continue
			}
			msg.actions = append(msg.actions, hubActionLine{sequence: ev.Sequence, text: hubThreadActionText(ev)})
		}
		return msg
	}
}

// hubThreadActionText describes one action event from the thread log.
func hubThreadActionText(ev threads.Event) string {
	var payload map[string]any
	_ = json.Unmarshal(ev.Payload, &payload)
	action := firstNonEmptyString(payload["action"], payload["kind"], payload["type"], ev.Kind)
	actor := hubActorFromAny(payload["actor"])
	if actor == "" {
		actor = firstNonEmptyString(payload["actor"], payload["author"], payload["by"])
	}
	text := strings.TrimSpace(action)
	if text == "" {
		text = "action"
	}
	switch strings.ToLower(text) {
	case "run_failed":
		return cloud.RunFailedMessage
	case "run_stopped", "run_cancelled", "run_canceled", "stopped", "cancelled", "canceled":
		return cloud.RunStoppedMessage
	case "run_started", "run_created", "run_queued":
		return "The cloud run started."
	}
	if strings.EqualFold(actor, "cloud-runner") || strings.EqualFold(actor, "system") {
		actor = ""
	}
	text = strings.ReplaceAll(text, "_", " ")
	switch strings.ToLower(text) {
	case "prompt":
		if actor != "" {
			return fmt.Sprintf("Prompt sent by %s.", actor)
		}
		return "Prompt sent."
	}
	if actor != "" {
		return fmt.Sprintf("Cloud action: %s by %s.", text, actor)
	}
	return fmt.Sprintf("Cloud action: %s.", text)
}

func firstNonEmptyString(vals ...any) string {
	for _, v := range vals {
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// hubActorFromAny decodes an actor object or string from an event payload.
func hubActorFromAny(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	var actor cloud.HubActor
	if json.Unmarshal(data, &actor) == nil {
		if label := actor.Label(); label != "" {
			return label
		}
	}
	var m map[string]any
	if json.Unmarshal(data, &m) == nil {
		return firstNonEmptyString(m["label"], m["name"], m["email"], m["user_id"], m["key"])
	}
	return ""
}

func hubActorLabel(res *cloud.HubActionResult) string {
	if res == nil || res.Event == nil {
		return ""
	}
	return hubActorFromAny(res.Event.Payload["actor"])
}

// showHubWaitingNotice adds the waiting line once for one wait and shows
// a status toast. A repeated call for the same wait adds nothing; a new
// wait replaces the old line. clearHubWaitingNotice removes it when the
// wait ends.
func (m *UI) showHubWaitingNotice(key, text string, kind util.InfoType) tea.Cmd {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if m.hubWaitingNoticeID != "" {
		if m.hubWaitingNoticeKey == key {
			return nil
		}
		m.clearHubWaitingNotice()
	}
	item := chat.NewShortenedItem(m.com.Styles, "Cloud: "+text)
	m.hubWaitingNoticeID = item.ID()
	m.hubWaitingNoticeKey = key
	m.chat.AppendMessages(item)
	if m.chat.Follow() {
		m.chat.ScrollToBottom()
	}
	msg := util.InfoMsg{Type: kind, Msg: text, TTL: 20 * time.Second}
	if m.status != nil {
		return m.status.Show(msg)
	}
	return nil
}

// clearHubWaitingNotice removes the waiting line once the wait ends.
func (m *UI) clearHubWaitingNotice() {
	if m.hubWaitingNoticeID == "" {
		return
	}
	m.chat.RemoveMessage(m.hubWaitingNoticeID)
	m.hubWaitingNoticeID = ""
	m.hubWaitingNoticeKey = ""
}

// hubNotice adds a persistent line to the transcript and a status toast.
func (m *UI) hubNotice(text string, kind util.InfoType) tea.Cmd {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	m.chat.AppendMessages(chat.NewShortenedItem(m.com.Styles, "Cloud: "+text))
	if m.chat.Follow() {
		m.chat.ScrollToBottom()
	}
	msg := util.InfoMsg{Type: kind, Msg: text, TTL: 20 * time.Second}
	if m.status != nil {
		return m.status.Show(msg)
	}
	return nil
}

// hubDenyNotice explains a refused prompt, answer or stop. A local run on
// another device already shows its one persistent Local line, so a refused
// action only raises the warning toast instead of repeating the line as a
// Cloud notice.
func (m *UI) hubDenyNotice(threadID string) tea.Cmd {
	if m.hubLocalReadOnly != nil && m.hubLocalReadOnly[threadID] != "" {
		msg := util.InfoMsg{Type: util.InfoTypeWarn, Msg: m.hubLocalReadOnly[threadID], TTL: 20 * time.Second}
		if m.status != nil {
			return m.status.Show(msg)
		}
		return nil
	}
	return m.hubNotice(m.hubPermissionMessage(threadID), util.InfoTypeWarn)
}

// hubLocalNotice adds one plain persistent line that says a local run
// belongs to another device, plus a status toast when a status bar is
// attached. It is safe on a UI without a workspace or a styled chat.
func (m *UI) hubLocalNotice(text string) tea.Cmd {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if m.com != nil {
		m.chat.AppendMessages(chat.NewShortenedItem(m.com.Styles, "Local: "+text))
		if m.chat.Follow() {
			m.chat.ScrollToBottom()
		}
	}
	msg := util.InfoMsg{Type: util.InfoTypeInfo, Msg: text, TTL: 20 * time.Second}
	if m.status != nil {
		return m.status.Show(msg)
	}
	return nil
}

// markHubLocalReadOnly records that a list row opened from a local run
// started on another device, so the chat view shows the read-only notice at
// open instead of waiting for a hub state frame or a refused prompt.
func (m *UI) markHubLocalReadOnly(threadID string) {
	if threadID == "" {
		return
	}
	if m.hubLocalReadOnly == nil {
		m.hubLocalReadOnly = make(map[string]string)
	}
	if m.hubLocalReadOnly[threadID] == "" {
		m.hubLocalReadOnly[threadID] = hubLocalReadOnlyMessage
	}
}

// hubLocalReadOnlyNotice returns the persistent Local line for a thread known
// to be a local read-only run, or nil when the thread is not one.
func (m *UI) hubLocalReadOnlyNotice(threadID string) tea.Cmd {
	if m.hubLocalReadOnly == nil {
		return nil
	}
	text := m.hubLocalReadOnly[threadID]
	if text == "" {
		return nil
	}
	return m.hubLocalNotice(text)
}

// hubRole returns the hub role for a thread when the hub reports one.
func (m *UI) hubRole(threadID string) string {
	if m.hubRoles == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(m.hubRoles[threadID]))
}

// hubLocalReadOnlyMessage is what a reader sees when a local run started
// on another device. The account refuses control from any other device, so
// the chat view shows it as read-only before the reader tries to act.
const hubLocalReadOnlyMessage = "This run is local and was started on another device. You can read it here, but only the device that started it can prompt, answer, or stop it."

// hubLocalRunReadOnly reports whether a hub state describes a local run
// this device may not control. A missing device id is treated as another
// device, because without a match the account refuses control.
func hubLocalRunReadOnly(state cloud.HubState, ownDeviceID string) (bool, string) {
	if state.Run == nil {
		// No run in this frame: keep any earlier local read-only result.
		return false, ""
	}
	if !state.Run.Local {
		return false, ""
	}
	own := strings.TrimSpace(ownDeviceID)
	device := strings.TrimSpace(state.Run.DeviceID)
	if own != "" && device != "" && own == device {
		return false, ""
	}
	return true, hubLocalReadOnlyMessage
}

// hubCurrentDeviceID returns this machine's local-run device id, when a
// workspace is attached.
func (m *UI) hubCurrentDeviceID() string {
	ws := m.hubCloud()
	if ws == nil {
		return ""
	}
	return ws.LocalDeviceID()
}

// noteHubLocalRun records whether the thread's current run is local and
// belongs to another device. It reports true when the thread just became
// read-only in this view, so the caller can show one plain notice.
func (m *UI) noteHubLocalRun(threadID string, state cloud.HubState) bool {
	if threadID == "" {
		return false
	}
	readOnly, message := hubLocalRunReadOnly(state, m.hubCurrentDeviceID())
	if !readOnly {
		// A state frame without a run does not prove the thread stopped
		// being local. Keep the known local status so a later state frame
		// does not add the same notice a second time.
		if state.Run != nil && m.hubLocalReadOnly != nil {
			delete(m.hubLocalReadOnly, threadID)
		}
		return false
	}
	if m.hubLocalReadOnly == nil {
		m.hubLocalReadOnly = make(map[string]string)
	}
	_, existed := m.hubLocalReadOnly[threadID]
	m.hubLocalReadOnly[threadID] = message
	return !existed
}

// hubCanPrompt reports whether this account may prompt/answer/cancel on the
// thread. A local run on another device blocks first; unknown roles stay
// allowed until the hub answers 403, so an older hub that omits role still
// works; a known view/comment role blocks before a request is attempted.
func (m *UI) hubCanPrompt(threadID string) bool {
	if m.hubBlocked != nil && m.hubBlocked[threadID] != "" {
		return false
	}
	if m.hubLocalReadOnly != nil && m.hubLocalReadOnly[threadID] != "" {
		return false
	}
	switch role := m.hubRole(threadID); role {
	case "view", "viewer", "comment", "commenter":
		return false
	case "":
		return true
	default:
		if strings.Contains(role, "view") || strings.Contains(role, "comment") {
			return false
		}
		return true
	}
}

// hubPermissionMessage explains plainly why an action is not allowed.
func (m *UI) hubPermissionMessage(threadID string) string {
	if m.hubBlocked != nil && m.hubBlocked[threadID] != "" {
		return m.hubBlocked[threadID]
	}
	if m.hubLocalReadOnly != nil && m.hubLocalReadOnly[threadID] != "" {
		return m.hubLocalReadOnly[threadID]
	}
	role := m.hubRole(threadID)
	if role == "" {
		role = "read-only"
	}
	return fmt.Sprintf("This cloud thread is shared with you as %s: you can read it, but you cannot prompt, answer, or stop a run here.", role)
}

// noteHubRole records the role the hub reports for the thread.
func (m *UI) noteHubRole(threadID, role string) {
	if threadID == "" || strings.TrimSpace(role) == "" {
		return
	}
	if m.hubRoles == nil {
		m.hubRoles = make(map[string]string)
	}
	m.hubRoles[threadID] = strings.ToLower(strings.TrimSpace(role))
}

// noteHubForbidden turns a hub 403 into a plain persistent refusal. A
// local-run 403 becomes the local read-only reason, so a reader knows the
// run belongs to another device rather than to a missing team permission.
func (m *UI) noteHubForbidden(threadID string, err error) bool {
	var httpErr *cloud.HubHTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != 403 {
		return false
	}
	if httpErr.Code == "local_run_read_only" || strings.Contains(strings.ToLower(httpErr.Message), "device") {
		if m.hubLocalReadOnly == nil {
			m.hubLocalReadOnly = make(map[string]string)
		}
		msg := strings.TrimSpace(httpErr.Message)
		if msg == "" {
			msg = hubLocalReadOnlyMessage
		}
		m.hubLocalReadOnly[threadID] = msg
		return true
	}
	if m.hubBlocked == nil {
		m.hubBlocked = make(map[string]string)
	}
	m.hubBlocked[threadID] = "The hub refused this action (HTTP 403): this account has no permission to prompt, answer, or stop runs on this thread."
	return true
}

func hubStateName(s cloud.HubState) string {
	name := strings.ToLower(strings.TrimSpace(s.State))
	if name == "" || name == "unknown" {
		if s.RunState != nil {
			name = strings.ToLower(strings.TrimSpace(fmt.Sprint(s.RunState)))
		}
	}
	if name == "" && s.Run != nil {
		name = strings.ToLower(strings.TrimSpace(s.Run.State))
	}
	return name
}

func hubNameActive(name string) bool {
	switch name {
	case "running", "waiting", "starting", "created", "queued", "stopping", "in_progress":
		return true
	}
	return false
}

func hubStateActive(s cloud.HubState) bool {
	switch hubStateName(s) {
	case "failed", "error":
		return false
	}
	if hubNameActive(hubStateName(s)) {
		return true
	}
	return s.Live || s.Attached
}

// applyHubState updates the chat view from one hub state and returns the
// commands needed to open/close a question form or finish a run.
func (m *UI) applyHubState(sessionID, threadID string, state cloud.HubState) []tea.Cmd {
	var cmds []tea.Cmd
	if state.Thread != nil && state.Thread.ID != "" {
		threadID = state.Thread.ID
	}
	m.noteHubRole(threadID, state.Role)
	if state.Thread != nil {
		m.noteHubRole(threadID, state.Thread.Role)
	}
	if m.noteHubLocalRun(threadID, state) {
		cmds = append(cmds, m.hubLocalNotice(hubLocalReadOnlyMessage))
	}
	if m.hubLastState == nil {
		m.hubLastState = make(map[string]string)
	}
	name := hubStateName(state)
	prev := m.hubLastState[sessionID]
	m.hubLastState[sessionID] = name

	active := hubStateActive(state)
	if active {
		m.markCloudActive(sessionID)
	} else {
		m.clearCloudTurn(sessionID)
	}

	// Announce a terminal state only when this view saw the run active.
	// Opening an already-finished thread should not claim it just finished.
	prevWasActive := prev != "" && hubNameActive(prev)
	if prev != name && prevWasActive {
		switch name {
		case "done", "completed":
			cmds = append(cmds, m.hubFinishCmd(sessionID, name, ""))
			cmds = append(cmds, m.hubNotice("Cloud run finished.", util.InfoTypeSuccess))
			cmds = append(cmds, m.hubSyncCmd(sessionID, threadID))
		case "failed", "error":
			reason := strings.TrimSpace(state.FailureReason)
			notice := "Cloud run failed: the hub reported state " + name + "."
			if reason != "" {
				notice = "Cloud run failed: " + reason
			}
			cmds = append(cmds, m.hubFinishCmd(sessionID, name, reason))
			cmds = append(cmds, m.hubNotice(notice, util.InfoTypeError))
			cmds = append(cmds, m.hubSyncCmd(sessionID, threadID))
		case "stopped", "cancelled", "canceled":
			cmds = append(cmds, m.hubFinishCmd(sessionID, name, ""))
			cmds = append(cmds, m.hubNotice(cloud.RunStoppedMessage, util.InfoTypeWarn))
			cmds = append(cmds, m.hubSyncCmd(sessionID, threadID))
		}
	}
	if prev != name && name == "" {
		// Keep the active marker honest when a finished view refreshes.
		if active {
			m.markCloudActive(sessionID)
		} else {
			m.clearCloudTurn(sessionID)
		}
	}

	cmds = append(cmds, m.applyHubQuestion(sessionID, threadID, state)...)
	return cmds
}

func (m *UI) hubFinishCmd(sessionID, state, errText string) tea.Cmd {
	ws := m.hubCloud()
	if ws == nil {
		return nil
	}
	return func() tea.Msg {
		ws.CloudThreadFinish(sessionID, state, errText)
		return nil
	}
}

// applyHubQuestion opens the normal chat's QuestionForm inline for a
// pending hub question when this account may answer.
func (m *UI) applyHubQuestion(sessionID, threadID string, state cloud.HubState) []tea.Cmd {
	q := cloud.ParseHubQuestion(state.PendingQuestion)
	if q == nil || !hubStateActive(state) {
		m.clearHubQuestionIfOpen(threadID)
		return nil
	}
	runID := state.RunID
	req := watchtower.QuestionFromHub(q, threadID, runID)
	if req == nil {
		return nil
	}
	if m.hubQuestionBatch == req.ID && m.hubQuestionThread == threadID {
		return nil // same pending question already shown
	}
	if refusal := m.teamAnswerRefusal(sessionID); refusal != "" {
		m.hubQuestionBatch = req.ID
		m.hubQuestionThread = threadID
		m.hubQuestionRun = runID
		return []tea.Cmd{m.showHubWaitingNotice("refuse:"+threadID+":"+req.ID, refusal, util.InfoTypeWarn)}
	}
	if !m.hubCanPrompt(threadID) {
		if m.hubQuestionBatch != req.ID {
			m.hubQuestionBatch = req.ID
			m.hubQuestionThread = threadID
			m.hubQuestionRun = runID
			text := "A cloud question is waiting, but " + m.hubPermissionMessage(threadID)
			return []tea.Cmd{m.showHubWaitingNotice("deny:"+threadID+":"+req.ID, text, util.InfoTypeWarn)}
		}
		return nil
	}
	form := dialog.NewQuestionForm(m.com.Styles, *req)
	form.OnAnswer = func(ans []question.Answer) {
		form.SetPendingCmd(m.answerHubQuestion(sessionID, threadID, runID, q, ans))
	}
	form.OnCancel = func() {
		m.clearHubQuestionState()
	}
	m.hubQuestionBatch = req.ID
	m.hubQuestionThread = threadID
	m.hubQuestionRun = runID
	m.activeInline = form
	m.textarea.Blur()
	m.focus = uiFocusEditor
	form.SetFocused(true)
	m.updateLayoutAndSize()
	return []tea.Cmd{m.showHubWaitingNotice("question:"+threadID+":"+req.ID, "The cloud agent is waiting for your answer.", util.InfoTypeInfo)}
}

// clearHubQuestionState forgets the tracked pending question fields and
// removes the waiting line, because the wait it named is over.
func (m *UI) clearHubQuestionState() {
	m.hubQuestionBatch = ""
	m.hubQuestionThread = ""
	m.hubQuestionRun = ""
	m.clearHubWaitingNotice()
}

// clearHubQuestionIfOpen closes the hub question form for a thread once
// the hub says the question is gone (answered elsewhere or run ended).
func (m *UI) clearHubQuestionIfOpen(threadID string) {
	if m.hubQuestionThread != threadID && threadID != "" {
		return
	}
	if m.hubQuestionBatch != "" {
		if _, ok := m.activeInline.(*dialog.QuestionForm); ok {
			m.activeInline = nil
			m.textarea.Focus()
			m.updateLayoutAndSize()
		}
	}
	m.clearHubQuestionState()
}

// handleHubSubmit sends a prompt for a hub-backed thread. It returns a
// plain refusal for view/comment roles instead of calling the hub.
func (m *UI) handleHubSubmit(sessionID, threadID, content string, attachments []message.Attachment) tea.Cmd {
	if sessionID == "" || threadID == "" {
		return util.ReportError(errors.New("No cloud thread is open."))
	}
	if refusal := m.teamPromptRefusal(sessionID); refusal != "" {
		return util.ReportInfo(refusal)
	}
	if !m.hubCanPrompt(threadID) {
		return m.hubDenyNotice(threadID)
	}
	if len(attachments) > 0 {
		return util.ReportWarn("Cloud threads sent through the hub take text prompts only; remove the attachments and send again.")
	}
	ws := m.hubCloud()
	if ws == nil {
		return util.ReportError(errors.New("Cloud threads need a local workspace (unavailable in client/server mode)"))
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return util.ReportWarn("A prompt cannot be empty.")
	}
	// The hub prompt route starts a detached cloud run when the thread is
	// idle, and queues behind the active run when one is still going. Both
	// stay on the hub, so the normal chat view sees the same stream.
	return func() tea.Msg {
		res, err := ws.CloudThreadPrompt(context.Background(), sessionID, threadID, trimmed)
		return hubActionMsg{kind: "prompt", sessionID: sessionID, threadID: threadID, label: trimmed, res: res, err: err}
	}
}

// answerHubQuestion sends the QuestionForm answer through the hub.
func (m *UI) answerHubQuestion(sessionID, threadID, runID string, q *cloud.HubQuestion, responses []question.Answer) tea.Cmd {
	if refusal := m.teamAnswerRefusal(sessionID); refusal != "" {
		return util.ReportInfo(refusal)
	}
	if !m.hubCanPrompt(threadID) {
		return m.hubDenyNotice(threadID)
	}
	ws := m.hubCloud()
	if ws == nil {
		return util.ReportError(errors.New("Cloud threads need a local workspace (unavailable in client/server mode)"))
	}
	var ans question.Answer
	if len(responses) > 0 {
		ans = responses[0]
	}
	qq := q
	if qq == nil {
		qq = &cloud.HubQuestion{}
	}
	payload := watchtower.HubAnswerFor(qq, ans)
	label := ans.FillInText
	if len(ans.SelectedIDs) > 0 {
		label = ans.SelectedIDs[0]
		for _, opt := range qq.Options {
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
	return func() tea.Msg {
		res, err := ws.CloudThreadAnswer(context.Background(), threadID, runID, payload)
		return hubActionMsg{kind: "answer", sessionID: sessionID, threadID: threadID, label: label, res: res, err: err}
	}
}

// hubCancelCmd asks the hub to stop the thread's running run.
func (m *UI) hubCancelCmd(sessionID, threadID string) tea.Cmd {
	if refusal := m.teamPromptRefusal(sessionID); refusal != "" {
		return util.ReportInfo(refusal)
	}
	if !m.hubCanPrompt(threadID) {
		return m.hubDenyNotice(threadID)
	}
	ws := m.hubCloud()
	if ws == nil {
		return util.ReportError(errors.New("Cloud threads need a local workspace (unavailable in client/server mode)"))
	}
	return func() tea.Msg {
		res, err := ws.CloudThreadCancel(context.Background(), threadID)
		return hubActionMsg{kind: "cancel", sessionID: sessionID, threadID: threadID, res: res, err: err}
	}
}

// handleHubAction reports the real result of a prompt, answer, or cancel,
// including the actor the hub recorded.
func (m *UI) handleHubAction(msg hubActionMsg) []tea.Cmd {
	var cmds []tea.Cmd
	threadID := msg.threadID
	if m.hubThreadFor(msg.sessionID) != "" {
		threadID = m.hubThreadFor(msg.sessionID)
	}
	actor := hubActorLabel(&msg.res)
	by := ""
	if actor != "" {
		by = " (recorded as by " + actor + ")"
	}
	if msg.err != nil {
		if m.noteHubForbidden(threadID, msg.err) {
			cmds = append(cmds, m.hubNotice(m.hubPermissionMessage(threadID), util.InfoTypeWarn))
			cmds = append(cmds, m.hubRefreshCmd(msg.sessionID, threadID))
			return cmds
		}
		plain := cloud.PlainError(msg.err)
		if plain != msg.err.Error() {
			cmds = append(cmds, m.hubNotice(plain, util.InfoTypeError))
		} else {
			cmds = append(cmds, m.hubNotice(fmt.Sprintf("Cloud %s failed: %v", msg.kind, msg.err), util.InfoTypeError))
		}
		cmds = append(cmds, m.hubRefreshCmd(msg.sessionID, threadID))
		return cmds
	}
	switch msg.kind {
	case "prompt":
		if msg.res.Queued {
			pos := msg.res.QueuePosition
			if pos > 0 {
				cmds = append(cmds, m.hubNotice(fmt.Sprintf("Prompt queued at position %d%s; it runs after the active run.", pos, by), util.InfoTypeInfo))
			} else {
				cmds = append(cmds, m.hubNotice("Prompt queued"+by+"; it runs after the active run.", util.InfoTypeInfo))
			}
		} else {
			cmds = append(cmds, m.hubNotice("Prompt sent to the cloud thread"+by+".", util.InfoTypeSuccess))
		}
	case "answer":
		label := msg.label
		if label != "" {
			label = " (" + label + ")"
		}
		m.clearHubQuestionState()
		cmds = append(cmds, m.hubNotice("Answer sent to the cloud agent"+label+by+".", util.InfoTypeSuccess))
	case "cancel":
		if msg.res.Delivered {
			cmds = append(cmds, m.hubNotice("Stop requested; the live cloud runner received it"+by+".", util.InfoTypeWarn))
		} else {
			cmds = append(cmds, m.hubNotice("Stop recorded on the hub"+by+".", util.InfoTypeWarn))
		}
	}
	cmds = append(cmds, m.hubRefreshCmd(msg.sessionID, threadID))
	return cmds
}

// handleHubStreamMsg handles one live frame from the hub stream.
func (m *UI) handleHubStreamMsg(msg hubStreamMsg) []tea.Cmd {
	if msg.sessionID != m.currentSessionID() || msg.seq != m.hubStream.seq || m.hubStream.stream == nil {
		return nil // stale read from a stream that moved on
	}
	var cmds []tea.Cmd
	if msg.err != nil {
		if errors.Is(msg.err, context.Canceled) || errors.Is(msg.err, io.EOF) {
			return nil
		}
		plain := cloud.PlainError(msg.err)
		if plain != msg.err.Error() {
			cmds = append(cmds, m.hubNotice(plain, util.InfoTypeWarn))
		} else {
			cmds = append(cmds, m.hubNotice("Cloud live stream stopped: "+msg.err.Error(), util.InfoTypeWarn))
		}
		return cmds
	}
	if msg.frameErr != nil {
		plain := cloud.PlainError(msg.frameErr)
		if plain != msg.frameErr.Error() {
			cmds = append(cmds, m.hubNotice(plain, util.InfoTypeError))
		} else {
			cmds = append(cmds, m.hubNotice("Cloud stream update failed: "+msg.frameErr.Error(), util.InfoTypeWarn))
		}
	}
	ev := msg.event
	handled := false
	if state, ok := cloud.ParseHubState(ev.Data); ok {
		handled = true
		cmds = append(cmds, m.applyHubState(msg.sessionID, msg.threadID, state)...)
	}
	if !handled {
		if q := hubFrameQuestion(ev); q != nil {
			state := cloud.HubState{ThreadID: msg.threadID, State: "waiting", PendingQuestion: q.Raw}
			cmds = append(cmds, m.applyHubQuestion(msg.sessionID, msg.threadID, state)...)
		}
	}
	if strings.EqualFold(ev.Event, "end") {
		// The hub closes the stream when a run ends. Reconnect after a
		// short pause so a new run on the same thread starts streaming
		// without hammering the API while the thread sits idle.
		sessionID, seq := msg.sessionID, msg.seq
		cmds = append(cmds, tea.Tick(2*time.Second, func(time.Time) tea.Msg {
			return hubReconnectMsg{sessionID: sessionID, seq: seq}
		}))
		return cmds
	}
	cmds = append(cmds, m.hubStreamStepCmd(&m.hubStream))
	return cmds
}

// hubFrameQuestion parses a question-shaped SSE frame.
func hubFrameQuestion(ev cloud.HubStreamEvent) *cloud.HubQuestion {
	data := bytes.TrimSpace(ev.Data)
	if len(data) == 0 {
		return nil
	}
	if !bytes.Contains(data, []byte(`"method"`)) && !strings.EqualFold(ev.Event, "question") {
		return nil
	}
	if !bytes.Contains(data, []byte("permission")) && !bytes.Contains(data, []byte("elicitation")) &&
		!bytes.Contains(data, []byte(`"ask"`)) && !strings.EqualFold(ev.Event, "question") {
		return nil
	}
	return cloud.ParseHubQuestion(data)
}
