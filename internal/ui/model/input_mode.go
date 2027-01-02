package model

import (
	"context"
	"errors"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// Mode banner copy shown in the status bar after switching modes.
const (
	planModeBannerMsg     = "Plan with Star before generating any code."
	sysadminModeBannerMsg = "All commands are unblocked. Use wisely."
	yeehawModeBannerMsg   = "Yeehaw mode: the agent runs unattended until the task is done."
	codeModeBannerMsg     = "Back to coding."
)

// modeBanner announces the mode the UI just landed in.
func modeBanner(mode uiInputMode, perm permission.Mode) tea.Cmd {
	switch {
	case mode == uiInputModePlan:
		return util.CmdHandler(util.InfoMsg{Type: util.InfoTypePlan, Msg: planModeBannerMsg})
	case perm == permission.ModeSysadmin:
		return util.CmdHandler(util.InfoMsg{Type: util.InfoTypeSysadmin, Msg: sysadminModeBannerMsg})
	case perm == permission.ModeYeehaw:
		return util.CmdHandler(util.InfoMsg{Type: util.InfoTypeInfo, Msg: yeehawModeBannerMsg})
	default:
		return util.CmdHandler(util.InfoMsg{Type: util.InfoTypeCode, Msg: codeModeBannerMsg})
	}
}

// toggleInputMode flips between code and plan. The named permission modes
// are picked from the mode menu, not from this cycle.
func (m *UI) toggleInputMode() tea.Cmd {
	if m.isAgentBusy() || m.modeSwitching {
		return util.ReportWarn("Agent is busy, please wait before switching input mode...")
	}
	if m.mode == uiInputModePlan {
		return m.setInputMode(modeSwitch{mode: uiInputModeCode})
	}
	return m.setInputMode(modeSwitch{mode: uiInputModePlan})
}

// togglePermissionMode flips the named permission mode target and announces
// where it landed.
func (m *UI) togglePermissionMode(target permission.Mode) tea.Cmd {
	if m.modeSwitching {
		return reportModeSwitching()
	}
	return m.toggleModeAndReport(target)
}

// reportModeSwitching says a mode switch is still in flight.
func reportModeSwitching() tea.Cmd {
	return util.ReportInfo("Switching input mode, one moment...")
}

// modeSwitch asks for a switch of the main agent.
type modeSwitch struct {
	mode uiInputMode
	// perm is the permission mode to switch to; nil leaves it alone.
	perm *permission.Mode
	// continueSessionID is the session to implement its plan in afterwards.
	continueSessionID string
}

// modeSwitchedMsg reports that the switch started by setInputMode finished.
type modeSwitchedMsg struct {
	mode              uiInputMode
	continueSessionID string
	// perm is the permission mode the switch wrote, if any.
	perm *permission.Mode
	// landed is set once the main agent changed, even if err is not nil
	// because refreshing its model failed after that.
	landed bool
	err    error
}

var errSwitchWhileBusy = errors.New("agent is busy")

func reportSwitchWhileBusy() tea.Cmd {
	return util.ReportWarn("Agent is busy, please wait before switching input mode...")
}

// setInputMode switches the main agent, unless a run or another switch is
// active. The switch runs in a command, as it is an HTTP round trip in
// client/server mode.
func (m *UI) setInputMode(sw modeSwitch) tea.Cmd {
	if m.modeSwitching {
		return reportModeSwitching()
	}
	agentID := config.AgentPlan
	if sw.mode == uiInputModeCode {
		agentID = config.AgentCoder
	}

	m.modeSwitching = true
	ws := m.com.Workspace
	return func() tea.Msg {
		msg := modeSwitchedMsg{mode: sw.mode, continueSessionID: sw.continueSessionID}
		if ws.AgentIsBusy() {
			msg.err = errSwitchWhileBusy
			return msg
		}
		if sw.perm != nil {
			ws.PermissionSetMode(*sw.perm)
			msg.perm = sw.perm
		}
		if msg.err = ws.AgentSetMain(agentID); msg.err != nil {
			return msg
		}
		msg.landed = true
		msg.err = ws.UpdateAgentModel(context.Background())
		return msg
	}
}

// applyModeSwitch finalizes an input-mode switch once the backend has
// settled. The mode only changes if the main agent did, so the editor never
// claims a mode the agent is not in.
func (m *UI) applyModeSwitch(msg modeSwitchedMsg) []tea.Cmd {
	m.modeSwitching = false
	if msg.landed {
		m.mode = msg.mode
		m.modeAdopted = false
	}
	// Carry the permission mode across the agent switch: the mode is
	// orthogonal to the input mode, but the workspace has to agree with the
	// editor prompt the switch is about to show. Yeehaw is session-scoped
	// and already armed by setYeehawMode, so do not write it workspace-wide
	// here.
	if msg.perm != nil {
		m.setPermissionMode(*msg.perm)
	} else if msg.landed && msg.mode == uiInputModeCode && m.permModeCached() != permission.ModeYeehaw {
		m.setPermissionMode(m.permModeCached())
	}
	// A probe from before the switch would undo both.
	m.busyFetchGen++
	m.setEditorPrompt(m.permModeCached())

	cmds := m.modeSwitchOutcome(msg)
	if m.resetModeAfterSwitch {
		m.resetModeAfterSwitch = false
		cmds = append(cmds, m.resetPlanModeState())
	}
	return cmds
}

// modeSwitchOutcome announces a finished switch and starts the work that
// waited for it.
func (m *UI) modeSwitchOutcome(msg modeSwitchedMsg) []tea.Cmd {
	if errors.Is(msg.err, errSwitchWhileBusy) {
		return []tea.Cmd{reportSwitchWhileBusy()}
	}
	if msg.err != nil {
		return []tea.Cmd{util.ReportError(msg.err)}
	}
	var cmds []tea.Cmd
	if msg.continueSessionID != "" && m.session != nil && m.session.ID == msg.continueSessionID {
		cmds = append(cmds, m.sendMessageInternal("Implement the plan.", true, false))
	}
	return append(cmds, modeBanner(msg.mode, m.permModeCached()))
}

// followMainAgent adopts the input mode of the workspace's main agent and
// reports whether the mode changed. Every client of a server workspace
// shares that agent, so this is how a switch another client made shows
// here. It never switches the agent itself, and it leaves the mode alone
// while this client's own switch is in flight or when the agent is unknown,
// as with a server too old to report it.
func (m *UI) followMainAgent(agent string) bool {
	if m.modeSwitching {
		return false
	}
	mode := m.mode
	switch agent {
	case config.AgentCoder:
		mode = uiInputModeCode
	case config.AgentPlan:
		mode = uiInputModePlan
	}
	if mode == m.mode {
		return false
	}
	m.mode = mode
	m.modeAdopted = true
	return true
}
