package model

// Wiring for the cloud terminal pane (GenLabsAI/star#54): the palette
// action, the workspace call that opens the run's terminal, and the
// close path that records the session end on the run.

import (
	"context"
	"errors"
	"path/filepath"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/cloud"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// cloudTerminalWorkspace is the optional workspace capability behind the
// terminal pane. AppWorkspace implements it; remote workspaces do not,
// so the TUI probes with a type assertion like cloud mode does.
type cloudTerminalWorkspace interface {
	CloudTerminalOpen(ctx context.Context, sessionID string, cols, rows int) (cloud.RunTerminal, *cloud.TerminalConn, error)
	CloudTerminalDial(ctx context.Context, term cloud.RunTerminal) (*cloud.TerminalConn, error)
	CloudTerminalClose(ctx context.Context, sessionID, runID, terminalSessionID string) error
}

// cloudTerminalFor reports the workspace's terminal capability, or nil.
func (m *UI) cloudTerminalFor() cloudTerminalWorkspace {
	if m.com == nil || m.com.Workspace == nil {
		return nil
	}
	opener, _ := m.com.Workspace.(cloudTerminalWorkspace)
	return opener
}

// errCloudTerminalUnavailable means this workspace cannot host a cloud
// terminal (for example client/server mode).
var errCloudTerminalUnavailable = errors.New("Cloud terminal needs a local workspace (unavailable in client/server mode)")

// cloudTerminalOpenMsg carries a connected terminal back to the UI.
type cloudTerminalOpenMsg struct {
	term cloud.RunTerminal
	conn *cloud.TerminalConn
	err  error
}

// openCloudTerminal opens a shell on the cloud machine behind the
// current session's run. The API proves the run belongs to this user and
// records the open; the connection is the browser side of the relay.
func (m *UI) openCloudTerminal() tea.Cmd {
	if m.cloudTerminal != nil {
		return nil
	}
	opener := m.cloudTerminalFor()
	if opener == nil {
		return util.ReportError(errCloudTerminalUnavailable)
	}
	sessionID := m.currentSessionID()
	if !m.cloudModeFor(sessionID) {
		return util.ReportInfo("Turn cloud mode on with /cloud first: the terminal opens on the cloud run's machine.")
	}
	cols, rows := terminalInnerSize(m.width, m.height)
	if cols < cloudTerminalMinCols || rows < cloudTerminalMinRows {
		return util.ReportInfo("The window is too small to open a terminal.")
	}
	return func() tea.Msg {
		term, conn, err := opener.CloudTerminalOpen(context.Background(), sessionID, cols, rows)
		return cloudTerminalOpenMsg{term: term, conn: conn, err: err}
	}
}

// adoptCloudTerminal builds the viewer once the connection is ready.
func (m *UI) adoptCloudTerminal(msg cloudTerminalOpenMsg) tea.Cmd {
	if msg.err != nil {
		return util.ReportError(msg.err)
	}
	if msg.conn == nil {
		return util.ReportError(errCloudTerminalUnavailable)
	}
	m.cloudTerminal = NewCloudTerminal(m.com, msg.conn, m.cloudTerminalLabel(), msg.term.RunID)
	m.cloudTerminalHandle = msg.term
	m.cloudTerminalRunID = msg.term.RunID
	m.cloudTerminalSession = msg.term.SessionID
	m.invalidateFrame()
	cmds := []tea.Cmd{m.cloudTerminal.ReadCmd()}
	if cmd := m.cloudTerminal.Resize(m.width, m.height); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

// reconnectCloudTerminal re-attaches a viewer whose connection dropped.
// The relay keeps the PTY (and the command in it) alive, so this returns
// to the same shell and replays the output the viewer missed.
func (m *UI) reconnectCloudTerminal() tea.Cmd {
	if m.cloudTerminal == nil || m.cloudTerminal.Active() {
		return nil
	}
	opener := m.cloudTerminalFor()
	if opener == nil || m.cloudTerminalHandle.RelayURL == "" {
		return nil
	}
	handle := m.cloudTerminalHandle
	return func() tea.Msg {
		conn, err := opener.CloudTerminalDial(context.Background(), handle)
		return cloudTerminalOpenMsg{term: handle, conn: conn, err: err}
	}
}

// closeCloudTerminal ends the viewer and records the close on the run.
// The record keeps the trail of who opened and closed a shell.
func (m *UI) closeCloudTerminal() tea.Cmd {
	term := m.cloudTerminal
	if term == nil {
		return nil
	}
	m.cloudTerminal = nil
	runID := m.cloudTerminalRunID
	sessionID := m.cloudTerminalSession
	m.cloudTerminalRunID = ""
	m.cloudTerminalSession = ""
	m.cloudTerminalHandle = cloud.RunTerminal{}
	_ = term.Close()
	m.invalidateFrame()

	opener := m.cloudTerminalFor()
	if opener == nil || sessionID == "" {
		return nil
	}
	starSessionID := m.currentSessionID()
	return func() tea.Msg {
		if err := opener.CloudTerminalClose(context.Background(), starSessionID, runID, sessionID); err != nil {
			return util.ReportError(err)()
		}
		return nil
	}
}

// cloudTerminalLabel names the machine in the pane header. It is the
// workspace directory name, which matches what the user recognises in
// the sidebar.
func (m *UI) cloudTerminalLabel() string {
	if m.com == nil || m.com.Workspace == nil {
		return "cloud machine"
	}
	name := filepath.Base(m.com.Workspace.WorkingDir())
	if name == "" || name == "." || name == string(filepath.Separator) {
		return "cloud machine"
	}
	return name
}
