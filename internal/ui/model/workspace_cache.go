package model

// Memoized workspace state.
//
// In client/server mode every workspace probe (busy checks, permission mode,
// queued prompts, agent readiness/model, LSP state) is a synchronous HTTP
// round-trip, and the Update goroutine is the render loop — blocking it
// freezes typing. The UI therefore never probes the workspace synchronously
// from Update or View. (The constructor is the one carve-out: New seeds the
// yolo and ready/model caches synchronously so the first frame has values to
// render; Init then refreshes them off-thread.)
//
//   - Reads (isAgentBusy, permModeCached, promptQueue, selectedLargeModel,
//     lspInfo) always return the memoized value, stale or not.
//   - State edges (message created, agent finished/errored, prompt
//     submitted, cancel, session switch, yolo toggle, model change, LSP
//     events) invalidate or write through the caches and dispatch an
//     off-thread refresh cmd.
//   - A TTL backstop at the end of Update re-dispatches a refresh whenever
//     the memoized state has gone stale, so unrelated churn (typing,
//     resize storms, spinner ticks) only ever schedules async work.
//
// Fresh values arrive as busyStateMsg / promptQueueMsg / lspStatesMsg and
// are applied on the Update goroutine, per the UI guidelines (no IO in
// Update, no model mutation inside commands).

import (
	"slices"
	"time"

	"github.com/charmbracelet/crush/internal/message"

	tea "charm.land/bubbletea/v2"

	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/workspace"
)

// busyCacheTTL bounds how long the memoized busy/permission state may go
// without a re-probe being scheduled. Package var so tests can pin it.
var busyCacheTTL = 500 * time.Millisecond

// yeehawFadeFrames is the number of update cycles the editor content fades
// out before the yeehaw placeholder takes over the editor region. The horse
// animation (not yet implemented) will occupy that region after the fade.
const yeehawFadeFrames = 10

// promptQueueTTL is the backstop refresh interval for the queued-prompt
// state; the queue is otherwise refreshed on event edges.
var promptQueueTTL = 2 * time.Second

// ttlCache memoizes one boolean workspace probe result.
type ttlCache struct {
	val bool
	at  time.Time
}

// fresh reports whether the cached value is within its TTL.
func (c *ttlCache) fresh(ttl time.Duration) bool {
	return !c.at.IsZero() && time.Since(c.at) < ttl
}

// set writes a known-good value through the cache.
func (c *ttlCache) set(val bool) {
	c.val = val
	c.at = time.Now()
}

// invalidate marks the value stale so the next Update-tail backstop
// re-probes; the last value keeps being served in the meantime.
func (c *ttlCache) invalidate() {
	c.at = time.Time{}
}

// ttlCacheMode memoizes one permission-mode workspace probe result.
type ttlCacheMode struct {
	val permission.Mode
	at  time.Time
}

// fresh reports whether the cached value is within its TTL.
func (c *ttlCacheMode) fresh(ttl time.Duration) bool {
	return !c.at.IsZero() && time.Since(c.at) < ttl
}

// set writes a known-good value through the cache.
func (c *ttlCacheMode) set(val permission.Mode) {
	c.val = val
	c.at = time.Now()
}

// invalidate marks the value stale so the next Update-tail backstop
// re-probes; the last value keeps being served in the meantime.
func (c *ttlCacheMode) invalidate() {
	c.at = time.Time{}
}

// busyStateMsg delivers the result of an off-thread busy/permission probe.
type busyStateMsg struct {
	// gen is the busy generation captured when the probe was dispatched.
	// A result whose generation no longer matches m.busyFetchGen started
	// before a newer state transition (optimistic send, invalidation,
	// session switch, ...) and is discarded, then re-fetched, so the
	// authoritative refresh is never lost to an older in-flight request.
	gen       uint64
	ready     bool
	agentBusy bool
	yolo      bool
	mode      permission.Mode
	// forSession is the session sessionBusy was probed for.
	forSession string
	// sessionBusy reports whether forSession itself has a run in flight,
	// unlike agentBusy, which any session or shell command sets.
	sessionBusy bool
	// backgroundJobs is how many background shells the agent has running
	// for forSession's tree.
	backgroundJobs int
	// model is the coordinator's active agent and selected model, fetched by
	// the same probe so the sidebar/landing model info renders from
	// memoized state and the input mode follows the shared agent. Zero (and
	// ignored) when ready is false.
	model workspace.AgentModel
}

// promptQueueMsg delivers the queued prompts fetched off-thread.
type promptQueueMsg struct {
	// forSession is the session the fetch was scoped to; a result that
	// raced a session switch is discarded and re-fetched.
	forSession string
	// gen is the queue generation captured at dispatch; like
	// busyStateMsg.gen it guards against a stale in-flight result
	// overwriting newer optimistic or invalidated queue state.
	gen     uint64
	prompts []string
}

// agentRunSubmittedMsg reports whether AgentRun accepted a prompt. A
// rejected prompt gets no RunComplete, so err must end its turn.
type agentRunSubmittedMsg struct {
	sessionID string
	// pendingID is the optimistic queue entry for the prompt, or zero.
	pendingID uint64
	err       error
}

// agentModelChangedMsg reports that the coordinator's model was updated
// (model selection, thinking toggle, reasoning effort), so the memoized
// ready/model state should be re-fetched without waiting for the TTL.
type agentModelChangedMsg struct{}

// agentModelChangedCmd is sequenced after cmds that call UpdateAgentModel so
// the refresh probes the coordinator only once the update has completed.
// Callers should reach for updateAgentModelCmd rather than sequencing this
// by hand.
func agentModelChangedCmd() tea.Msg { return agentModelChangedMsg{} }

// currentSessionID returns the active session's ID, or "" when none.
func (m *UI) currentSessionID() string {
	if m.session == nil {
		return ""
	}
	return m.session.ID
}

// invalidateBusyCaches marks all memoized workspace probe state stale and
// bumps the busy generation so any in-flight probe result is discarded when
// it lands. Called by handlers for events that change agent or permission
// state.
func (m *UI) invalidateBusyCaches() {
	m.agentBusyCache.invalidate()
	m.modeCache.invalidate()
	m.busyFetchGen++
}

// invalidatePromptQueue bumps the prompt-queue generation so any in-flight
// queue fetch result is discarded when it lands (and re-fetched) instead of
// overwriting newer optimistic or cleared queue state.
func (m *UI) invalidatePromptQueue() {
	m.promptQueueGen++
}

// dispatchBusyRefresh returns a command that probes the workspace busy and
// permission state off the Update goroutine, delivering a busyStateMsg. It
// returns nil while a probe is already in flight. The closure captures only
// locals (never m) so it is safe off-thread; state is applied by
// applyBusyState on the Update goroutine.
func (m *UI) dispatchBusyRefresh() tea.Cmd {
	if m.busyFetchInFlight || m.com == nil || m.com.Workspace == nil {
		return nil
	}
	m.busyFetchInFlight = true
	ws := m.com.Workspace
	gen := m.busyFetchGen
	sessionID := m.currentSessionID()
	return func() tea.Msg {
		st := busyStateMsg{gen: gen, forSession: sessionID}
		st.ready, st.agentBusy, st.model = probeAgent(ws)
		if st.ready && sessionID != "" {
			var model workspace.AgentModel
			st.sessionBusy, model = ws.AgentSessionStatus(sessionID)
			// The session's model, when known, stands in for the default;
			// the agent is the workspace's either way.
			if model.ModelCfg.Model != "" {
				model.Agent = st.model.Agent
				st.model = model
			}
			st.backgroundJobs = ws.AgentRunningBackgroundJobs(sessionID)
		}
		st.yolo = ws.PermissionSessionSkipRequests(sessionID)
		st.mode = ws.PermissionSessionMode(sessionID)
		return st
	}
}

// agentStatusProber is implemented by workspaces that can report the
// agent's readiness, busy state and model in one round trip.
type agentStatusProber interface {
	AgentStatus() workspace.AgentStatus
}

// probeAgent reports whether the agent is ready and, when it is, whether
// it is busy and which model it runs. It runs off the Update goroutine.
func probeAgent(ws workspace.Workspace) (ready, busy bool, model workspace.AgentModel) {
	if p, ok := ws.(agentStatusProber); ok {
		s := p.AgentStatus()
		if s.ReadyErr != nil {
			return false, false, workspace.AgentModel{}
		}
		return true, s.Busy, s.Model
	}
	if !ws.AgentIsReady() {
		return false, false, workspace.AgentModel{}
	}
	return true, ws.AgentIsBusy(), ws.AgentModel()
}

// updateAgentModelCmd sequences a coordinator model rebuild
// (UpdateAgentModel) with the invalidation of the memoized ready/model
// state. Callers wrap their pre-work in pre; the memoized model must only
// be re-probed after the rebuild lands (a synchronous HTTP round-trip in
// client/server mode), so the message drives the refresh instead of each
// call site remembering to.
func (m *UI) updateAgentModelCmd(pre tea.Cmd) tea.Cmd {
	return tea.Sequence(pre, agentModelChangedCmd)
}

// applyBusyState stores an off-thread probe result and reacts to busy
// edges (todo spinner, pills). Runs on the Update goroutine.
func (m *UI) applyBusyState(msg busyStateMsg) []tea.Cmd {
	m.busyFetchInFlight = false
	if msg.gen != m.busyFetchGen {
		// This probe started before a newer state transition (optimistic
		// send, invalidation, session switch, ...). Discard its result and
		// re-dispatch so the required authoritative refresh is not lost
		// merely because this older request was in flight.
		if cmd := m.dispatchBusyRefresh(); cmd != nil {
			return []tea.Cmd{cmd}
		}
		return nil
	}
	prevBusy := m.isAgentBusy()
	prevYolo := m.yoloModeCached()
	prevMode := m.modeCache.val
	m.agentBusyCache.set(msg.agentBusy)
	m.yoloCache.set(msg.yolo)
	m.modeCache.set(msg.mode)
	m.agentReady = msg.ready
	// Follow the provider of the model in view, as on a session switch.
	if prev, next := m.agentModel.ModelCfg.Provider, msg.model.ModelCfg.Provider; prev != "" && next != "" && next != prev {
		m.applyThemeForProvider(next)
	}
	m.agentModel = msg.model
	modeChanged := m.followMainAgent(msg.model.Agent)
	if prevYolo != msg.yolo || prevMode != msg.mode || modeChanged {
		// A remote/async toggle changed the permission or input mode:
		// update the editor prompt function so the prompt icon/style tracks
		// the new mode. The cache is written above and the placeholder is
		// refreshed by the Update tail.
		m.setEditorPrompt(msg.mode)
	}

	var cmds []tea.Cmd

	// The permission mode is per session, so the yeehaw presentation follows
	// the session in view: re-opening a session that is still on autopilot
	// brings its horse back, and a normal session never inherits it from the
	// one we just left. A probe for another session, or one taken before the
	// agent is ready, carries no authority over what is on screen.
	if msg.ready && m.hasSession() && msg.forSession == m.currentSessionID() {
		if m.yeehawAdoptProbe {
			m.yeehawAdoptProbe = false
			if cmd := m.adoptYeehawMode(msg.mode); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		if cmd := m.syncYeehawFromMode(msg.mode); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	busy := m.isAgentBusy()
	if busy {
		// A session reload that raced an unpopulated busy cache (the
		// zero-value read at boot) froze the animation clock even though
		// the agent is working. The authoritative probe re-enables it so
		// freshly rendered spinners tick. When the probe reports idle the
		// reload gate stands, keeping ghost spinners still.
		m.animClock.frozen = false
	}
	if m.hasSession() && hasInProgressTodo(m.session.Todos) && busy && !m.todoIsSpinning {
		m.todoIsSpinning = true
	}
	if m.todoIsSpinning && !busy {
		m.todoIsSpinning = false
	}
	m.probedSession = msg.forSession
	m.probedSessionBusy = msg.sessionBusy
	m.backgroundJobs = msg.backgroundJobs
	switch {
	case msg.sessionBusy:
		m.adoptRunningTurn(msg.forSession)
	case m.pending.adopted && m.pending.sessionID == msg.forSession:
		// No RunComplete reached this client for a turn it only adopted.
		m.endPendingTurn(msg.forSession)
	}
	if prevBusy != busy {
		m.renderPills()
	}
	return cmds
}

// dispatchPromptQueueRefresh returns a command that fetches the queued
// prompts off the Update goroutine, delivering a promptQueueMsg. It returns
// nil while a fetch is already in flight. With no active session the queue
// is simply cleared.
func (m *UI) dispatchPromptQueueRefresh() tea.Cmd {
	if m.promptQueueInFlight || m.com == nil || m.com.Workspace == nil {
		return nil
	}
	if !m.hasSession() {
		m.promptQueueCheckedAt = time.Now()
		// Bump the generation so any in-flight fetch scoped to the
		// now-departed session is discarded rather than repopulating the
		// queue.
		m.invalidatePromptQueue()
		prev := m.promptQueue.Shown()
		m.promptQueue.Reset()
		if prev != 0 {
			m.updateLayoutAndSize()
		}
		return nil
	}
	m.promptQueueInFlight = true
	ws := m.com.Workspace
	sessionID := m.session.ID
	gen := m.promptQueueGen
	return func() tea.Msg {
		msg := promptQueueMsg{forSession: sessionID, gen: gen}
		if ws.AgentIsReady() {
			msg.prompts = ws.AgentQueuedPromptsList(sessionID)
		}
		return msg
	}
}

// applyPromptQueue stores an off-thread queue fetch and re-layouts when the
// count changed. Runs on the Update goroutine.
func (m *UI) applyPromptQueue(msg promptQueueMsg) []tea.Cmd {
	m.promptQueueInFlight = false
	if msg.forSession != m.currentSessionID() || msg.gen != m.promptQueueGen {
		// The fetch raced a session switch or a newer queue transition
		// (submit, clear, invalidation). Discard the stale result and
		// re-fetch so newer state is not clobbered and the authoritative
		// refresh is not lost to this older in-flight request.
		if cmd := m.dispatchPromptQueueRefresh(); cmd != nil {
			return []tea.Cmd{cmd}
		}
		return nil
	}
	m.promptQueueCheckedAt = time.Now()
	prevItems := m.promptQueue.Items()
	m.promptQueue.SetFetched(msg.prompts)
	itemsChanged := !slices.Equal(prevItems, m.promptQueue.Items())
	countChanged := len(prevItems) != m.promptQueue.Shown()
	// A report waits in the queue until the model reads it, but its
	// subagent is already done.
	for _, prompt := range msg.prompts {
		if report, ok := message.ParseSubAgentReportPrompt(prompt); ok && !report.IsJob() {
			m.markDispatchReported(report.Label)
		}
	}
	if countChanged {
		m.updateLayoutAndSize()
	} else if itemsChanged {
		m.renderPills()
	}
	return nil
}

// staleWorkspaceRefreshCmds is the TTL backstop, called at the tail of
// Update: when any memoized workspace state has outlived its TTL (and no
// event edge refreshed it), schedule an off-thread re-probe. It never does
// IO itself — a couple of time comparisons per message at most.
func (m *UI) staleWorkspaceRefreshCmds() []tea.Cmd {
	if m.com == nil || m.com.Workspace == nil {
		return nil
	}
	var cmds []tea.Cmd
	if !m.agentBusyCache.fresh(busyCacheTTL) || !m.modeCache.fresh(busyCacheTTL) {
		if cmd := m.dispatchBusyRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if m.hasSession() && time.Since(m.promptQueueCheckedAt) >= promptQueueTTL {
		if cmd := m.dispatchPromptQueueRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if time.Since(m.lspCheckedAt) >= lspStatesTTL {
		if cmd := m.dispatchLSPRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	if time.Since(m.mcpCheckedAt) >= mcpStatesTTL {
		if cmd := m.dispatchMCPRefresh(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return cmds
}

// toggleYoloMode flips permission auto-approval and writes the new value
// through the yolo cache (no re-probe needed) and the editor prompt. Shared
// by the direct keybinding and the commands-dialog action so both stay
// write-through. Returns the new mode.
func (m *UI) setPermissionMode(mode permission.Mode) {
	sessionID := m.currentSessionID()
	m.com.Workspace.PermissionSetSessionMode(sessionID, mode)
	m.com.Workspace.PermissionSetMode(mode)
	m.modeCache.set(mode)
	yolo := mode == permission.ModeYolo
	m.yoloCache.set(yolo)
	m.busyFetchGen++
	m.setEditorPrompt(mode)
}

func (m *UI) toggleYoloMode() bool {
	sessionID := m.currentSessionID()
	yolo := !m.com.Workspace.PermissionSessionSkipRequests(sessionID)
	m.com.Workspace.PermissionSetSessionSkipRequests(sessionID, yolo)
	m.yoloCache.set(yolo)

	var mode permission.Mode = permission.ModeNormal
	if yolo {
		mode = permission.ModeYolo
	}
	m.com.Workspace.PermissionSetSessionMode(sessionID, mode)
	m.com.Workspace.PermissionSetMode(mode)
	m.modeCache.set(mode)

	// Supersede any in-flight busy/yolo probe: its result carries the old
	// generation and would otherwise overwrite the value we just wrote.
	// Bump the generation (rather than invalidateBusyCaches, which would
	// clear the fresh value) so applyBusyState's guard discards and
	// re-dispatches the stale probe.
	m.busyFetchGen++
	m.setEditorPrompt(mode)
	// Any explicit toggle hands YOLO ownership back to the user; the
	// Shift+Tab cycle re-claims it right after its own call.
	m.cycleYolo = false
	return yolo
}

// yoloModeCached reports the memoized skip-requests flag.
func (m *UI) yoloModeCached() bool {
	return m.yoloCache.val
}

// permModeCached reports the memoized permission mode. Toggles write
// through the cache; the Update-tail backstop keeps it bounded-stale
// otherwise.
func (m *UI) permModeCached() permission.Mode {
	if m.modeCache.val == "" {
		return permission.ModeNormal
	}
	return m.modeCache.val
}

// yoloActive reports whether the memoized permission mode skips permission
// prompts. Sysadmin skips them too, differing from yolo only in dropping the
// exec-time block list, which the input-mode cycle has no stake in.
func (m *UI) yoloActive() bool {
	return m.permModeCached().SkipsPrompts()
}

// setYeehawMode enables or disables yeehaw mode for the current session.
// When enabling, it retires the editor in favor of the galloping horse lane
// and moves focus off the editor so the user can step away. When disabling,
// it restores the editor and focus. Enabling returns the horse clock command;
// disabling returns nil.
func (m *UI) setYeehawMode(enable bool) tea.Cmd {
	sessionID := m.currentSessionID()
	if sessionID == "" {
		return nil
	}
	if enable {
		// Yeehaw = skip permission requests + autonomous loop. Set both so
		// the session behaves like a --yeehaw launch.
		m.com.Workspace.PermissionSetSessionSkipRequests(sessionID, true)
		// The skip flag is workspace-wide, as it is for a --yeehaw launch;
		// the mode below stays session-scoped.
		m.com.Workspace.PermissionSetSkipRequests(true)
		// The mode is written for this session only. Writing it globally
		// would make every other session fall back to yeehaw, handing them
		// autopilot and a horse they never asked for.
		m.com.Workspace.PermissionSetSessionMode(sessionID, permission.ModeYeehaw)
		m.modeCache.set(permission.ModeYeehaw)
		m.yoloCache.set(true)
		m.busyFetchGen++
		m.yeehawActive = true
		m.rememberYeehaw(sessionID, true)
		m.yeehawSessionID = sessionID
		// Capture the editor content for the fade-out and clear the textarea
		// so new keystrokes cannot land in a retired editor.
		m.yeehawFadeContent = m.textarea.View()
		m.yeehawFadeFrames = yeehawFadeFrames
		m.textarea.SetValue("")
		m.textarea.SetPromptFunc(4, m.yeehawPromptFunc)
		// Move focus off the retired editor so the user cannot type into it.
		m.focus = uiFocusMain
		m.updateLayoutAndSize()
		m.yeehawHorseTick = 0
		return m.armYeehawHorse()
	} else {
		m.com.Workspace.PermissionSetSessionMode(sessionID, permission.ModeNormal)
		m.com.Workspace.PermissionSetSkipRequests(false)
		m.modeCache.set(permission.ModeNormal)
		m.yoloCache.set(false)
		m.busyFetchGen++
		m.yeehawActive = false
		m.rememberYeehaw(sessionID, false)
		m.yeehawFadeContent = ""
		m.yeehawFadeFrames = 0
		m.yeehawHorseGen++
		m.yeehawHorseTick = 0
		m.setEditorPrompt(permission.ModeNormal)
		m.focus = uiFocusEditor
		m.invalidateFrame()
		m.updateLayoutAndSize()
		return nil
	}
}

// syncYeehawFromMode retires the yeehaw presentation when the workspace
// reports that the session in view left autopilot. A probe may only ever
// retire the horse, never raise it: the reported mode falls back to the
// workspace-wide mode for a session that has no mode of its own, and arming
// from that fallback is how the horse used to follow the user onto a session
// they never armed. Raising belongs to the user's action (setYeehawMode), to
// a --yeehaw launch (adoptYeehawMode) and to re-entering an armed session
// (switchYeehawSession).
func (m *UI) syncYeehawFromMode(mode permission.Mode) tea.Cmd {
	if mode == permission.ModeYeehaw || !m.yeehawActive {
		return nil
	}
	return m.setYeehawPresentation(false)
}

// adoptYeehawMode applies the mode a --yeehaw launch established for the
// session that was just loaded. Only the first probe for a freshly loaded
// session may adopt it, before any switch could be confused with the
// workspace-wide fallback.
func (m *UI) adoptYeehawMode(mode permission.Mode) tea.Cmd {
	if mode != permission.ModeYeehaw {
		return nil
	}
	m.rememberYeehaw(m.currentSessionID(), true)
	return m.setYeehawPresentation(true)
}

// switchYeehawSession hands the horse to the session being left and restores
// whatever the session being entered was left with. A session the user never
// armed has no entry, so it never inherits the horse from the one before it.
func (m *UI) switchYeehawSession(from, to string) tea.Cmd {
	if from == to {
		return nil
	}
	m.rememberYeehaw(from, m.yeehawActive)
	m.yeehawSessionID = to
	return m.setYeehawPresentation(m.yeehawSessions[to])
}

// rememberYeehaw records whether a session was showing the horse.
func (m *UI) rememberYeehaw(sessionID string, active bool) {
	if sessionID == "" {
		return
	}
	if !active {
		delete(m.yeehawSessions, sessionID)
		return
	}
	if m.yeehawSessions == nil {
		m.yeehawSessions = map[string]bool{}
	}
	m.yeehawSessions[sessionID] = true
}

// setYeehawPresentation shows or hides the yeehaw presentation for the
// session in view.
func (m *UI) setYeehawPresentation(want bool) tea.Cmd {
	if want == m.yeehawActive {
		return nil
	}
	if want {
		m.yeehawActive = true
		m.yeehawSessionID = m.currentSessionID()
		// No fade on re-entry: any editor content belongs to a session we
		// are not looking at, so replaying it would animate stale text.
		m.yeehawFadeContent = ""
		m.yeehawFadeFrames = 0
		m.textarea.SetPromptFunc(4, m.yeehawPromptFunc)
		m.focus = uiFocusMain
		m.yeehawHorseTick = 0
		m.updateLayoutAndSize()
		return m.armYeehawHorse()
	}
	// The session left autopilot (we switched away, or the agent reverted the
	// mode): restore the editor and focus so the user gets a ready prompt
	// back instead of a retired placeholder.
	m.yeehawActive = false
	m.yeehawFadeContent = ""
	m.yeehawFadeFrames = 0
	m.yeehawHorseGen++
	m.yeehawHorseTick = 0
	m.setEditorPrompt(permission.ModeNormal)
	m.focus = uiFocusEditor
	m.invalidateFrame()
	m.updateLayoutAndSize()
	return nil
}
