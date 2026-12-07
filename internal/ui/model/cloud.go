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

// handoffRunner is the optional workspace capability behind "move this to
// the cloud". AppWorkspace implements it; a remote workspace does not.
type handoffRunner interface {
	AgentHandoffToCloud(ctx context.Context, sessionID string) (handoff.Summary, error)
}

// handoffDoneMsg reports a finished tree publish. The export and push run
// off the UI goroutine, so the palette stays responsive.
type handoffDoneMsg struct {
	sessionID string
	summary   handoff.Summary
	err       error
}

// handoffReturner is the optional workspace capability behind "bring this
// back" and "reclaim". A remote workspace does not implement it.
type handoffReturner interface {
	AgentHandoffToLocal(ctx context.Context, sessionID string) (handoff.ReturnSummary, error)
	AgentReclaimHandoff(ctx context.Context, sessionID string) error
}

// handoffReturnDoneMsg reports a finished return trip.
type handoffReturnDoneMsg struct {
	sessionID string
	summary   handoff.ReturnSummary
	err       error
}

// handoffReclaimDoneMsg reports that the local machine took the tree back.
type handoffReclaimDoneMsg struct {
	sessionID string
	err       error
}

// handoffToLocal wakes the cloud machine so its resume step snapshots the
// tree, then applies that tree here. Diverged local edits are never
// overwritten: the cloud copy lands in a side worktree instead.
func (m *UI) handoffToLocal() tea.Cmd {
	loadCmd, err := m.ensureSession()
	if err != nil {
		return util.ReportError(err)
	}
	if m.com == nil || m.com.Workspace == nil {
		return util.ReportError(errors.New("Handoff needs a local workspace (unavailable in client/server mode)"))
	}
	runner, _ := m.com.Workspace.(handoffReturner)
	if runner == nil {
		return util.ReportError(errors.New("Handoff needs a local workspace (unavailable in client/server mode)"))
	}
	sessionID := m.currentSessionID()
	cmds := []tea.Cmd{util.ReportInfo("Bringing this session's working tree back from the cloud…")}
	if loadCmd != nil {
		cmds = append(cmds, loadCmd)
	}
	cmds = append(cmds, func() tea.Msg {
		summary, herr := runner.AgentHandoffToLocal(context.Background(), sessionID)
		return handoffReturnDoneMsg{sessionID: sessionID, summary: summary, err: herr}
	})
	return tea.Batch(cmds...)
}

// reclaimHandoff keeps local editing as the authoritative copy and bumps
// the lease epoch so a cloud bundle still in flight is refused.
func (m *UI) reclaimHandoff() tea.Cmd {
	sessionID := m.currentSessionID()
	cmd := func() tea.Msg {
		var rerr error
		if m.com != nil && m.com.Workspace != nil {
			if runner, ok := m.com.Workspace.(handoffReturner); ok {
				rerr = runner.AgentReclaimHandoff(context.Background(), sessionID)
			}
		}
		return handoffReclaimDoneMsg{sessionID: sessionID, err: rerr}
	}
	return cmd
}

// handoffToCloud publishes the current session's dirty tree and flips the
// session to cloud mode. The next prompt runs on the cloud machine from the
// published tree; nothing about the local checkout changes.
func (m *UI) handoffToCloud() tea.Cmd {
	loadCmd, err := m.ensureSession()
	if err != nil {
		return util.ReportError(err)
	}
	if m.com == nil || m.com.Workspace == nil {
		return util.ReportError(errors.New("Handoff needs a local workspace (unavailable in client/server mode)"))
	}
	runner, _ := m.com.Workspace.(handoffRunner)
	if runner == nil {
		return util.ReportError(errors.New("Handoff needs a local workspace (unavailable in client/server mode)"))
	}
	sessionID := m.currentSessionID()
	cmds := []tea.Cmd{util.ReportInfo("Bundling this session's working tree for the cloud…")}
	if loadCmd != nil {
		cmds = append(cmds, loadCmd)
	}
	cmds = append(cmds, func() tea.Msg {
		summary, herr := runner.AgentHandoffToCloud(context.Background(), sessionID)
		return handoffDoneMsg{sessionID: sessionID, summary: summary, err: herr}
	})
	return tea.Batch(cmds...)
}

// shortHandoffID trims a handoff id for the one-line status row. The
// full id is still in the handoff branch, the log and the transcript note.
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
	if trimmed == "/cloud work" || trimmed == "/cloud list" {
		return true, m.openCloudWorkList()
	}
	if trimmed == "/cloud push" || strings.HasPrefix(trimmed, "/cloud push ") {
		return true, m.handleCloudPush(strings.TrimSpace(strings.TrimPrefix(trimmed, "/cloud push")))
	}
	if trimmed == "/cloud" || strings.HasPrefix(trimmed, "/cloud ") {
		return true, m.toggleCloudMode(strings.TrimSpace(strings.TrimPrefix(trimmed, "/cloud")))
	}
	if m.cloudModeFor(m.currentSessionID()) {
		return true, m.sendCloudMessage(content, attachments)
	}
	return false, nil
}

// toggleCloudMode flips cloud mode for the current session. /cloud
// toggles, /cloud on|off sets explicitly; anything else explains usage.
func (m *UI) toggleCloudMode(arg string) tea.Cmd {
	loadCmd, err := m.ensureSession()
	if err != nil {
		return util.ReportError(err)
	}
	var cmds []tea.Cmd
	if loadCmd != nil {
		cmds = append(cmds, loadCmd)
	}
	runner := m.cloudRunnerFor()
	if runner == nil {
		cmds = append(cmds, util.ReportError(errors.New("Cloud mode needs a local workspace (unavailable in client/server mode)")))
		return tea.Batch(cmds...)
	}
	sessionID := m.currentSessionID()
	current := m.cloudModeFor(sessionID)
	next := current
	switch arg {
	case "", "toggle":
		next = !current
	case "on":
		next = true
	case "off":
		next = false
	default:
		cmds = append(cmds, util.ReportInfo("Usage: /cloud [on|off]"))
		return tea.Batch(cmds...)
	}
	// Refuse the move before cloud mode turns on when the whole thread
	// cannot travel. The error says how large it is; nothing is dropped.
	if next && !current {
		if checker, ok := runner.(cloudTranscriptChecker); ok {
			if err := checker.CloudTranscriptCheck(context.Background(), sessionID); err != nil {
				cmds = append(cmds, util.ReportError(err))
				return tea.Batch(cmds...)
			}
		}
	}
	m.setCloudMode(sessionID, next)
	on := next
	m.status.SetSessionPlace(m.sessionPlaceFor(sessionID), m.cloudMachineFor(sessionID))
	cmds = append(cmds, m.persistSessionWhere(sessionID, on))
	if on {
		cmds = append(cmds, util.ReportInfo("Cloud mode on — prompts run on a cloud machine"))
		// A preview appears by itself when a server starts up there, so
		// watch from the moment the machine is in use.
		if cmd := m.startPreviewWatch(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	} else {
		// Switching back to local while the cloud machine holds the tree
		// must not silently create a second writer. Reclaim bumps the
		// epoch, which refuses any bundle still in flight.
		cmds = append(cmds, m.reclaimHandoff())
		cmds = append(cmds, util.ReportInfo("Cloud mode off — prompts run locally"))
	}
	return tea.Batch(cmds...)
}

// cloudWorkLister is the workspace capability behind the cloud work
// list. The list and the transcripts come from the account record, so a
// reopened app can show work that ran while it was closed.
type cloudWorkLister interface {
	CloudWork(ctx context.Context) ([]threads.Work, error)
	OpenCloudWork(ctx context.Context, threadID, title string) (session.Session, error)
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
type cloudWorkOpenedMsg struct {
	sessionID string
	err       error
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
func (m *UI) openCloudWorkItem(threadID, title string) tea.Cmd {
	lister := m.cloudWorkFor()
	if lister == nil {
		return util.ReportError(errors.New("Cloud work needs a local workspace (unavailable in client/server mode)"))
	}
	return func() tea.Msg {
		sess, err := lister.OpenCloudWork(context.Background(), threadID, title)
		return cloudWorkOpenedMsg{sessionID: sess.ID, err: err}
	}
}

// cloudTranscriptChecker is the workspace capability behind the pre-switch
// transcript check. AppWorkspace implements it; remote workspaces do not.
type cloudTranscriptChecker interface {
	CloudTranscriptCheck(ctx context.Context, sessionID string) error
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
// on the orb; this is how the user accepts them. An empty branch gets a
// per-session default so the command works without typing an argument.
func (m *UI) handleCloudPush(branch string) tea.Cmd {
	if !m.cloudModeFor(m.currentSessionID()) {
		return util.ReportInfo("Turn cloud mode on with /cloud, then use /cloud push <branch> to publish the work.")
	}
	if branch == "" {
		id := m.currentSessionID()
		if len(id) > 8 {
			id = id[:8]
		}
		branch = "star/cloud-" + id
	}
	prompt := fmt.Sprintf("Commit all the changes you made on this cloud machine with a clear message, then push them to branch %q, creating it if needed. If the branch already exists, update it. Do not print credentials. Report the branch name, commit SHA, and files changed.", branch)
	return m.sendCloudMessage(prompt, nil)
}

// sendCloudMessage submits one prompt to the cloud runner. It first
// checks whether the turn needs a GitHub token and, if so, asks for one
// without starting the turn yet.
func (m *UI) sendCloudMessage(content string, attachments []message.Attachment) tea.Cmd {
	runner := m.cloudRunnerFor()
	if runner == nil {
		return util.ReportError(errors.New("Cloud mode needs a local workspace (unavailable in client/server mode)"))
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
		return util.ReportError(errors.New("Cloud mode needs a local workspace (unavailable in client/server mode)"))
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
