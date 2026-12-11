package model

import (
	"context"
	"errors"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// Harness mode runs a session's prompts through the Claude Code harness on
// this machine. Claude Code keeps its own tools, subagents, hooks, memory
// files and permission decisions; its ACP events land in the local message
// store as native assistant and tool-call parts, so rendering, spinner,
// cancellation and turn lifetime all flow through the normal pipeline.
// Only the model-call loop differs from a native star turn.
//
// harnessRunner is the optional workspace capability behind harness mode.
// AppWorkspace implements it; remote workspaces do not.
type harnessRunner interface {
	AgentRunHarness(ctx context.Context, sessionID, prompt string, attachments ...message.Attachment) error
}

// harnessRunnerFor reports the workspace's harness capability, or nil when
// harness turns are unavailable (e.g. client/server mode).
func (m *UI) harnessRunnerFor() harnessRunner {
	if m.com == nil || m.com.Workspace == nil {
		return nil
	}
	runner, _ := m.com.Workspace.(harnessRunner)
	return runner
}

// setHarnessMode writes the session's harness flag, allocating the map on
// first use so a UI built without NewUI cannot panic on a nil map.
func (m *UI) setHarnessMode(sessionID string, on bool) {
	if sessionID == "" {
		return
	}
	if m.harnessSessions == nil {
		m.harnessSessions = make(map[string]bool)
	}
	m.harnessSessions[sessionID] = on
}

// harnessModeFor reports whether harness mode is enabled for the session.
func (m *UI) harnessModeFor(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	return m.harnessSessions[sessionID]
}

// markHarnessActive records that a harness turn started for the session.
func (m *UI) markHarnessActive(sessionID string) {
	if sessionID == "" {
		return
	}
	if m.harnessActive == nil {
		m.harnessActive = make(map[string]bool)
	}
	m.harnessActive[sessionID] = true
}

// harnessActiveFor reports whether a harness turn is currently running for
// the session.
func (m *UI) harnessActiveFor(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	return m.harnessActive[sessionID]
}

// clearHarnessTurn retires the in-flight marker for a finished harness
// turn. It runs on the RunComplete path every turn ends through.
func (m *UI) clearHarnessTurn(sessionID string) {
	if sessionID == "" {
		return
	}
	delete(m.harnessActive, sessionID)
}

// handleHarnessSubmit intercepts /harness commands and routes harness-mode
// prompts to the Claude Code harness. It reports whether it handled the
// submission; when false, the normal path owns the content.
func (m *UI) handleHarnessSubmit(content string, attachments []message.Attachment) (bool, tea.Cmd) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "/harness" || strings.HasPrefix(trimmed, "/harness ") {
		return true, m.toggleHarnessMode(strings.TrimSpace(strings.TrimPrefix(trimmed, "/harness")))
	}
	if m.harnessModeFor(m.currentSessionID()) {
		return true, m.startHarnessSend(content, attachments)
	}
	return false, nil
}

// toggleHarnessMode flips harness mode for the current session. /harness
// toggles, /harness on|off sets explicitly; anything else explains usage.
func (m *UI) toggleHarnessMode(arg string) tea.Cmd {
	loadCmd, err := m.ensureSession()
	if err != nil {
		return util.ReportError(err)
	}
	var cmds []tea.Cmd
	if loadCmd != nil {
		cmds = append(cmds, loadCmd)
	}
	if m.harnessRunnerFor() == nil {
		cmds = append(cmds, util.ReportError(errors.New("Harness mode needs a local workspace (unavailable in client/server mode)")))
		return tea.Batch(cmds...)
	}
	sessionID := m.currentSessionID()
	switch arg {
	case "", "toggle":
		m.setHarnessMode(sessionID, !m.harnessModeFor(sessionID))
	case "on":
		m.setHarnessMode(sessionID, true)
	case "off":
		m.setHarnessMode(sessionID, false)
	default:
		cmds = append(cmds, util.ReportInfo("Usage: /harness [on|off]"))
		return tea.Batch(cmds...)
	}
	on := m.harnessModeFor(sessionID)
	m.status.SetHarnessMode(on)
	if on {
		cmds = append(cmds, util.ReportInfo("Claude Code harness on — prompts run through Claude Code on this machine"))
	} else {
		cmds = append(cmds, util.ReportInfo("Claude Code harness off — prompts run through star's own agent"))
	}
	return tea.Batch(cmds...)
}

// startHarnessSend submits one prompt to the harness. It mirrors
// startCloudSend's pending-turn and optimistic-busy sequence so the echo,
// spinner, esc, and RunComplete retirement behave identically; only the
// execution backend differs.
func (m *UI) startHarnessSend(content string, attachments []message.Attachment) tea.Cmd {
	runner := m.harnessRunnerFor()
	if runner == nil {
		return util.ReportError(errors.New("Harness mode needs a local workspace (unavailable in client/server mode)"))
	}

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
	if m.harnessActiveFor(sessionID) || m.turnInFlight(sessionID) {
		return util.ReportWarn("A harness turn is running: it takes one prompt at a time. esc cancels it, then send this.")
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
	m.markHarnessActive(sessionID)
	cmds = append(cmds, func() tea.Msg {
		// AgentRunHarness is fire-and-forget like AgentRun: it returns
		// once the turn is accepted. Failures to start it surface here;
		// run failures and cancellation surface through the message
		// stream and the terminal RunComplete.
		err := runner.AgentRunHarness(context.Background(), sessionID, content, attachments...)
		if errors.Is(err, context.Canceled) {
			err = nil
		}
		return agentRunSubmittedMsg{sessionID: sessionID, err: err}
	})
	return tea.Batch(cmds...)
}
