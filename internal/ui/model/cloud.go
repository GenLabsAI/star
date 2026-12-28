package model

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/handoff"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/sessionruntime"
	"github.com/charmbracelet/crush/internal/threads"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/dialog"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// Cloud mode runs a session's prompts on a cloud machine through the
// Agent Jobs API and streams the cloud agent's ACP events back into the
// local message store as native assistant/tool-call parts. Rendering,
// spinner, cancellation, and turn lifetime all flow through the normal
// pipeline, so a cloud turn looks exactly like a local one apart from
// the CLOUD badge in the status bar.
//
// cloudRunner is the optional workspace capability behind cloud mode.
// AppWorkspace implements it; remote workspaces do not, so the TUI
// probes with a type assertion instead of extending the Workspace
// interface.
type cloudRunner interface {
	AgentRunCloud(ctx context.Context, sessionID, prompt string, attachments ...message.Attachment) error
}

// cloudRunnerFor reports the workspace's cloud capability, or nil when
// cloud turns are unavailable (e.g. client/server mode).
func (m *UI) cloudRunnerFor() cloudRunner {
	if m.com == nil || m.com.Workspace == nil {
		return nil
	}
	runner, _ := m.com.Workspace.(cloudRunner)
	return runner
}

// handoffRunner is the optional workspace capability behind "move this
// thread to the cloud". AppWorkspace implements it; a remote workspace
// does not.
type handoffRunner interface {
	AgentHandoffToCloud(ctx context.Context, sessionID string) (handoff.Summary, error)
}

// cloudTranscriptChecker is the workspace capability behind the pre-move
// transcript check. AppWorkspace implements it; remote workspaces do not.
type cloudTranscriptChecker interface {
	CloudTranscriptCheck(ctx context.Context, sessionID string) error
}

// handoffDoneMsg reports a finished tree publish. The export and push run
// off the UI goroutine, so typing stays responsive.
type handoffDoneMsg struct {
	sessionID string
	summary   handoff.Summary
	err       error
}

// handoffToCloud is `/cloud`: it publishes the current session's dirty
// tree, records the move and flips the session to cloud mode. The thread
// stays the same: the next prompt runs on the cloud machine from exactly
// this tree and with this conversation as its history.
//
// There is no return trip. A second /cloud on a session that already
// moved says so instead of pretending to bring it back.
func (m *UI) handoffToCloud() tea.Cmd {
	loadCmd, err := m.ensureSession()
	if err != nil {
		return util.ReportError(err)
	}
	if m.com == nil || m.com.Workspace == nil {
		return util.ReportError(errors.New("Star cannot move this thread without a local workspace."))
	}
	runner, _ := m.com.Workspace.(handoffRunner)
	if runner == nil {
		return util.ReportError(errors.New("Star cannot move this thread without a local workspace."))
	}
	sessionID := m.currentSessionID()
	if m.cloudModeFor(sessionID) {
		return util.ReportInfo("This thread already runs in the cloud, and there is no way back.")
	}
	var cmds []tea.Cmd
	if loadCmd != nil {
		cmds = append(cmds, loadCmd)
	}
	cmds = append(cmds, func() tea.Msg {
		// Refuse the move before anything is published or written when
		// the whole thread cannot travel. The laptop tree stays untouched.
		if checker, ok := m.com.Workspace.(cloudTranscriptChecker); ok {
			if cerr := checker.CloudTranscriptCheck(context.Background(), sessionID); cerr != nil {
				return handoffDoneMsg{sessionID: sessionID, err: cerr}
			}
		}
		summary, herr := runner.AgentHandoffToCloud(context.Background(), sessionID)
		return handoffDoneMsg{sessionID: sessionID, summary: summary, err: herr}
	})
	return tea.Batch(cmds...)
}

// shortHandoffID trims a handoff id for the one-line status row. The
// full id is still in the handoff branch and the log.
func shortHandoffID(id string) string {
	if len(id) <= 12 {
		return id
	}
	return id[:12]
}

// sessionLocation is the UI's cached view of a session's persisted
// runtime record: which machine its turns run on, and, for a cloud
// session, the machine it is attached to. A missing entry means the
// record has not been read yet, which is different from "local".
type sessionLocation struct {
	cloud   bool
	machine string
}

// sessionRuntimeStore is the optional workspace capability behind the
// persisted "where it runs" record. AppWorkspace implements it; a remote
// workspace does not, because the record lives with the session
// database on the server.
type sessionRuntimeStore interface {
	SessionRuntime(ctx context.Context, sessionID string) (sessionruntime.Runtime, error)
	SetSessionWhere(ctx context.Context, sessionID string, where sessionruntime.Where) error
}

// sessionRuntimeStoreFor reports the workspace's location-record
// capability, or nil when this frontend cannot know (client/server mode).
func (m *UI) sessionRuntimeStoreFor() sessionRuntimeStore {
	if m.com == nil || m.com.Workspace == nil {
		return nil
	}
	store, _ := m.com.Workspace.(sessionRuntimeStore)
	return store
}

// sessionRuntimeMsg carries the persisted record for a session that was
// just loaded, read off the UI goroutine.
type sessionRuntimeMsg struct {
	sessionID string
	runtime   sessionruntime.Runtime
	err       error
}

// loadSessionRuntime reads where the session runs from the session's own
// record. A session with no record has never run in the cloud and is
// reported as local, which is what it is.
func (m *UI) loadSessionRuntime(sessionID string) tea.Cmd {
	store := m.sessionRuntimeStoreFor()
	if store == nil || sessionID == "" {
		return nil
	}
	return func() tea.Msg {
		rt, err := store.SessionRuntime(context.Background(), sessionID)
		if errors.Is(err, sessionruntime.ErrNotFound) {
			rt, err = sessionruntime.Runtime{SessionID: sessionID, Where: sessionruntime.WhereLocal}, nil
		}
		return sessionRuntimeMsg{sessionID: sessionID, runtime: rt, err: err}
	}
}

// applySessionLocation caches a persisted record so the status bar and
// prompt routing agree with it.
func (m *UI) applySessionLocation(rt sessionruntime.Runtime) {
	if rt.SessionID == "" {
		return
	}
	if m.locations == nil {
		m.locations = make(map[string]sessionLocation)
	}
	m.locations[rt.SessionID] = sessionLocation{
		cloud:   rt.Where == sessionruntime.WhereCloud,
		machine: cloudMachineLabel(rt),
	}
}

// cloudMachineLabel names the machine a cloud session is attached to.
// Star has no stable host name for an ephemeral orb, so the cloud session
// id is the identity that is actually known; it is shortened to stay
// readable in the status bar.
func cloudMachineLabel(rt sessionruntime.Runtime) string {
	if rt.Where != sessionruntime.WhereCloud {
		return ""
	}
	id := strings.TrimSpace(rt.CloudSessionID)
	if len(id) > 8 {
		id = id[:8]
	}
	return id
}

// setCloudMode writes the session's location in memory, allocating the
// map on first use so a UI built without NewUI (tests, embedders) cannot
// panic on a nil map. Persisting the change is persistSessionWhere's job.
func (m *UI) setCloudMode(sessionID string, on bool) {
	if sessionID == "" {
		return
	}
	if m.locations == nil {
		m.locations = make(map[string]sessionLocation)
	}
	loc := m.locations[sessionID]
	loc.cloud = on
	if !on {
		loc.machine = ""
	}
	m.locations[sessionID] = loc
}

// persistSessionWhere writes the session's new location to the session
// record, so a restart keeps it.
func (m *UI) persistSessionWhere(sessionID string, cloud bool) tea.Cmd {
	store := m.sessionRuntimeStoreFor()
	if store == nil || sessionID == "" {
		return nil
	}
	where := sessionruntime.WhereLocal
	if cloud {
		where = sessionruntime.WhereCloud
	}
	return func() tea.Msg {
		if err := store.SetSessionWhere(context.Background(), sessionID, where); err != nil {
			return util.NewErrorMsg(err)
		}
		return nil
	}
}

// markCloudActive records that a cloud turn started for the session.
func (m *UI) markCloudActive(sessionID string) {
	if sessionID == "" {
		return
	}
	if m.cloudActive == nil {
		m.cloudActive = make(map[string]bool)
	}
	m.cloudActive[sessionID] = true
}

// cloudModeFor reports whether cloud mode is enabled for the session.
func (m *UI) cloudModeFor(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	return m.locations[sessionID].cloud
}

// cloudMachineFor reports the cloud machine label recorded for the
// session, or the empty string when it runs locally or is not known yet.
func (m *UI) cloudMachineFor(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	return m.locations[sessionID].machine
}

// sessionPlaceFor reports where the session's turns run, as far as this
// frontend can tell. Without a persisted record (remote workspace) it
// returns PlaceUnknown rather than claiming the wrong machine.
func (m *UI) sessionPlaceFor(sessionID string) SessionPlace {
	if sessionID == "" {
		return PlaceUnknown
	}
	loc, ok := m.locations[sessionID]
	if !ok {
		return PlaceUnknown
	}
	if loc.cloud {
		return PlaceCloud
	}
	return PlaceLocal
}

// cloudActiveFor reports whether a cloud turn is currently running for
// the session. It mirrors the workspace-side registry so esc and the
// busy indicator work even when the local coordinator is not ready.
func (m *UI) cloudActiveFor(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	return m.cloudActive[sessionID]
}

// clearCloudTurn retires the in-flight marker for a finished cloud
// turn. It runs on the RunComplete path every turn ends through.
func (m *UI) clearCloudTurn(sessionID string) {
	if sessionID == "" {
		return
	}
	delete(m.cloudActive, sessionID)
}

// handleCloudSubmit intercepts /cloud commands and routes cloud-mode
// prompts to the cloud runner. It reports whether it handled the
// submission; when false, the normal local path owns the content.
func (m *UI) handleCloudSubmit(content string, attachments []message.Attachment) (bool, tea.Cmd) {
	trimmed := strings.TrimSpace(content)
	if handled, cmd := m.handleTeamsSubmit(trimmed); handled {
		return true, cmd
	}
	if trimmed == "/cloud work" || trimmed == "/cloud list" {
		return true, m.openCloudWorkList()
	}
	if trimmed == "/cloud push" || strings.HasPrefix(trimmed, "/cloud push ") {
		return true, m.handleCloudPush(strings.TrimSpace(strings.TrimPrefix(trimmed, "/cloud push")))
	}
	if trimmed == "/cloud" || trimmed == "/cloud move" {
		return true, m.handoffToCloud()
	}
	if strings.HasPrefix(trimmed, "/cloud ") {
		return true, util.ReportInfo("Type /cloud to move this thread and its files to the cloud. There is no way back.")
	}
	if sid := m.currentSessionID(); m.hubModeFor(sid) {
		return true, m.handleHubSubmit(sid, m.hubThreadFor(sid), content, attachments)
	}
	if m.cloudModeFor(m.currentSessionID()) {
		if refusal := m.teamPromptRefusal(m.currentSessionID()); refusal != "" {
			return true, util.ReportInfo(refusal)
		}
		return true, m.sendCloudMessage(content, attachments)
	}
	return false, nil
}

// cloudWorkLister is the workspace capability behind the cloud work
// list. The list and the transcripts come from the account record, so a
// reopened app can show work that ran while it was closed.
type cloudWorkLister interface {
	CloudWork(ctx context.Context) ([]threads.Work, error)
	OpenCloudWork(ctx context.Context, threadID, title string) (session.Session, error)
	OpenTeamThread(ctx context.Context, threadID, title string) (session.Session, threads.Access, error)
}

// cloudSessionSync pulls account events into a session that already
// points at a thread; optional, so client/server mode still compiles.
type cloudSessionSync interface {
	CloudSyncSession(ctx context.Context, sessionID string)
}

// cloudWorkMsg carries the account's cloud runs into Update.
type cloudWorkMsg struct {
	items []threads.Work
	err   error
}

// cloudWorkOpenedMsg carries the session a cloud turn now shows in.
// access and hasAccess are set for a team thread.
type cloudWorkOpenedMsg struct {
	sessionID     string
	threadID      string
	access        threads.Access
	hasAccess     bool
	localReadOnly bool
	err           error
}

func (m *UI) cloudWorkFor() cloudWorkLister {
	if m.com == nil || m.com.Workspace == nil {
		return nil
	}
	lister, _ := m.com.Workspace.(cloudWorkLister)
	return lister
}

// openCloudWorkList reads the account's cloud runs off the UI goroutine
// and opens the list.
func (m *UI) openCloudWorkList() tea.Cmd {
	lister := m.cloudWorkFor()
	if lister == nil {
		return util.ReportError(errors.New("Cloud work needs a local workspace (unavailable in client/server mode)"))
	}
	return func() tea.Msg {
		items, err := lister.CloudWork(context.Background())
		dialog.SortCloudWork(items)
		return cloudWorkMsg{items: items, err: err}
	}
}

// openCloudWorkItem opens one cloud turn and imports its transcript.
// A team thread opens through OpenTeamThread and carries its access.
// localReadOnly marks a row that the account listed as a local run started
// on another device, so the chat view shows the read-only notice at open.
func (m *UI) openCloudWorkItem(threadID, title, team string, localReadOnly bool) tea.Cmd {
	lister := m.cloudWorkFor()
	if lister == nil {
		return util.ReportError(errors.New("Cloud work needs a local workspace (unavailable in client/server mode)"))
	}
	return func() tea.Msg {
		if team != "" {
			sess, access, err := lister.OpenTeamThread(context.Background(), threadID, title)
			if err == nil && access.Team == "" {
				access.Team = team
			}
			return cloudWorkOpenedMsg{sessionID: sess.ID, threadID: threadID, access: access, hasAccess: true, localReadOnly: localReadOnly, err: err}
		}
		sess, err := lister.OpenCloudWork(context.Background(), threadID, title)
		return cloudWorkOpenedMsg{sessionID: sess.ID, threadID: threadID, localReadOnly: localReadOnly, err: err}
	}
}

// cloudTokenCheckMsg asks whether a cloud prompt needs a GitHub token
// before it starts. The check runs off the UI goroutine because
// discovery may shell out to credential helpers.
type cloudTokenCheckMsg struct {
	sessionID   string
	content     string
	attachments []message.Attachment
	need        bool
}

// cloudPromptPending is a prompt waiting for the GitHub token dialog.
type cloudPromptPending struct {
	sessionID   string
	content     string
	attachments []message.Attachment
}

// cloudTokenChecker is the workspace capability behind the token prompt.
type cloudTokenChecker interface {
	CloudGitTokenRequired(ctx context.Context, sessionID, prompt string) bool
}

// cloudTokenStore accepts a token pasted for one session, in memory.
type cloudTokenStore interface {
	SetCloudGitToken(sessionID, token string)
	SkipCloudGitToken(sessionID string)
}

// handleCloudPush asks the cloud agent to publish its work. Changes stay
// on the cloud machine; this is how the user accepts them. An empty
// branch gets a per-session default so the command works without typing
// an argument.
func (m *UI) handleCloudPush(branch string) tea.Cmd {
	if !m.cloudModeFor(m.currentSessionID()) {
		return util.ReportInfo("Type /cloud to move this thread to the cloud first, then /cloud push <branch> to publish the work.")
	}
	if branch == "" {
		id := m.currentSessionID()
		if len(id) > 8 {
			id = id[:8]
		}
		branch = "star/cloud-" + id
	}
	prompt := fmt.Sprintf("Commit all the changes you made on this cloud machine with a clear message, then push them to branch %q, creating it if needed. If the branch already exists, update it. Do not print credentials. Report the branch name, commit SHA, and files changed.", branch)
	if sid := m.currentSessionID(); m.hubModeFor(sid) {
		return m.handleHubSubmit(sid, m.hubThreadFor(sid), prompt, nil)
	}
	return m.sendCloudMessage(prompt, nil)
}

// sendCloudMessage submits one prompt to the cloud runner. It first
// checks whether the turn needs a GitHub token and, if so, asks for one
// without starting the turn yet.
func (m *UI) sendCloudMessage(content string, attachments []message.Attachment) tea.Cmd {
	runner := m.cloudRunnerFor()
	if runner == nil {
		return util.ReportError(errors.New("Star cannot run this thread in the cloud without a local workspace."))
	}
	checker, ok := runner.(cloudTokenChecker)
	if !ok {
		return m.startCloudSend(content, attachments)
	}
	sessionID := m.currentSessionID()
	return func() tea.Msg {
		return cloudTokenCheckMsg{
			sessionID:   sessionID,
			content:     content,
			attachments: attachments,
			need:        checker.CloudGitTokenRequired(context.Background(), sessionID, content),
		}
	}
}

// startCloudSend submits one prompt to the cloud runner. It mirrors
// sendMessageInternal's pending-turn and optimistic-busy sequence so
// the echo, spinner, esc, and RunComplete retirement behave
// identically; only the execution backend differs.
func (m *UI) startCloudSend(content string, attachments []message.Attachment) tea.Cmd {
	runner := m.cloudRunnerFor()
	if runner == nil {
		return util.ReportError(errors.New("Star cannot run this thread in the cloud without a local workspace."))
	}

	// Any new prompt supersedes a pending, unconfirmed plan.
	m.setPlanReadyPending("")
	m.turnOutcome = ""

	var cmds []tea.Cmd
	loadCmd, err := m.ensureSession()
	if err != nil {
		return util.ReportError(err)
	}
	if loadCmd != nil {
		cmds = append(cmds, loadCmd)
	}

	sessionID := m.currentSessionID()
	if m.cloudActiveFor(sessionID) || m.turnInFlight(sessionID) {
		// A cloud turn streams from a remote runner that takes one prompt
		// per turn: there is no channel to fold a message into a turn
		// already running. Say so, and keep the text in the editor so
		// nothing is dropped.
		return util.ReportWarn("Cloud turns can't be steered: a cloud session runs one prompt at a time. esc cancels it, then send this.")
	}
	common.StartTurn(sessionID)
	if m.showPendingTurn(sessionID, content, attachments) {
		m.chat.ScrollToBottom()
	}

	ctx := context.Background()
	cmds = append(cmds, func() tea.Msg {
		for _, path := range m.sessionFileReads {
			m.com.Workspace.FileTrackerRecordRead(ctx, m.session.ID, path)
			m.com.Workspace.LSPStart(ctx, path)
		}
		return nil
	})

	m.agentBusyCache.set(true)
	m.busyFetchGen++
	m.invalidatePromptQueue()
	m.cloudActive[sessionID] = true
	cmds = append(cmds, func() tea.Msg {
		// AgentRunCloud is fire-and-forget like AgentRun: it returns
		// once the cloud turn is accepted. Failures to start it surface
		// here; run failures and cancellation surface through the
		// message stream and the terminal RunComplete.
		err := runner.AgentRunCloud(context.Background(), sessionID, content, attachments...)
		if errors.Is(err, context.Canceled) {
			err = nil
		}
		return agentRunSubmittedMsg{sessionID: sessionID, err: err}
	})
	return tea.Batch(cmds...)
}
