package cmd

import (
	"fmt"
	"log/slog"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/event"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/common"
	ui "github.com/charmbracelet/crush/internal/ui/model"
	"github.com/charmbracelet/crush/internal/workspace"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/spf13/cobra"
)

type splashReadyMsg struct {
	model   *ui.UI
	ws      workspace.Workspace
	cleanup func()
	err     error
}

type launcherReleasedMsg struct{}

// splashQuitKey quits from the splash screen. Ctrl+C is a request to leave
// even before the UI exists; dropping it there made the splash eat a press
// that the quit dialog never saw.
var splashQuitKey = key.NewBinding(key.WithKeys("ctrl+c"))

type splashModel struct {
	cmd               *cobra.Command
	sessionID         string
	continueLast      bool
	width             int
	height            int
	model             *ui.UI
	ws                workspace.Workspace
	cleanup           func()
	initializationErr error
	program           *tea.Program
	handshake         *launcherHandshake
	rendered          bool
	pendingReady      *splashReadyMsg
	launcherReleased  bool
}

func newSplashModel(cmd *cobra.Command, sessionID string, continueLast bool) *splashModel {
	return &splashModel{cmd: cmd, sessionID: sessionID, continueLast: continueLast}
}

func (m *splashModel) Init() tea.Cmd {
	// The launcher has already released the terminal before the program is
	// started (see rootCmd), so this only needs to report our first frame
	// and let the launcher exit.
	return func() tea.Msg { return launcherReleasedMsg{} }
}

func (m *splashModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.model != nil {
		return m.model.Update(msg)
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		if m.launcherReleased && m.pendingReady != nil && m.width > 0 && m.height > 0 {
			return m, m.transitionToUI(m.pendingReady)
		}
	case tea.KeyPressMsg:
		if key.Matches(msg, splashQuitKey) {
			return m, tea.Quit
		}
	case splashReadyMsg:
		if msg.err != nil {
			m.initializationErr = msg.err
			return m, tea.Quit
		}
		if m.launcherReleased && m.width > 0 && m.height > 0 {
			return m, m.transitionToUI(&msg)
		}
		m.pendingReady = &msg
	case launcherReleasedMsg:
		m.launcherReleased = true
		if m.handshake != nil {
			m.handshake.notifyRendered()
		}
		// The launcher kept the alternate screen active through the handoff,
		// so this is the same buffer it painted the splash on. Clear it now
		// that this process is drawing, then let the UI take over.
		clear := func() tea.Msg { return tea.ClearScreen() }
		if m.pendingReady != nil && m.width > 0 && m.height > 0 {
			return m, tea.Batch(clear, m.transitionToUI(m.pendingReady))
		}
		return m, clear
	}
	return m, nil
}

func (m *splashModel) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	if m.model != nil {
		return m.model.Draw(scr, area)
	}
	return nil
}

func (m *splashModel) View() tea.View {
	if m.model != nil {
		return m.model.View()
	}

	var v tea.View
	// The core takes over the screen the launcher opened instead of adopting
	// it: the core resets every mode the splash or a previous program left set,
	// then its own renderer clears the buffer and composes the first frame from
	// an empty model, so nothing the splash painted survives.
	//
	// Declaring it on the very first view is what puts the renderer in
	// fullscreen mode before it paints a single cell. Inline mode positions
	// frames with relative cursor moves, tabs and bare newlines, which assumes
	// a cursor and a line-feed behaviour the core did not establish; fullscreen
	// mode addresses every cell absolutely instead.
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "Star"
	v.Content = ""
	return v
}

func (m *splashModel) transitionToUI(ready *splashReadyMsg) tea.Cmd {
	m.pendingReady = nil
	m.model = ready.model
	// The UI keeps the fullscreen view the splash declared, so the renderer
	// never changes screen mode mid-stream and no frame is ever positioned
	// relative to a cursor the core did not place.
	m.model.SetAltScreen(true)
	m.ws = ready.ws
	m.cleanup = ready.cleanup
	if m.program != nil {
		go m.ws.Subscribe(m.program)
	}
	newModel, updateCmd := m.model.Update(tea.WindowSizeMsg{Width: m.width, Height: m.height})
	m.model = newModel.(*ui.UI)
	initCmd := m.model.Init()
	return tea.Batch(updateCmd, initCmd)
}

func (m *splashModel) initialize() splashReadyMsg {
	ws, cleanup, err := setupWorkspace(m.cmd)
	if err != nil {
		return splashReadyMsg{err: err}
	}

	sessionID := m.sessionID
	if sessionID != "" {
		sess, err := resolveWorkspaceSessionID(m.cmd.Context(), ws, sessionID)
		if err != nil {
			cleanup()
			return splashReadyMsg{err: err}
		}
		sessionID = sess.ID
	}

	// Long-lived TUI hosts the durable wakeup timers; one-shot
	// commands must never arm them (see ArmWakeupTimers).
	if appWs, ok := ws.(*workspace.AppWorkspace); ok {
		if err := appWs.ArmWakeupTimers(m.cmd.Context()); err != nil {
			slog.Warn("Failed to arm saved wakeups", "error", err)
		}
	}

	event.AppInitialized()
	return splashReadyMsg{
		model:   ui.New(common.DefaultCommon(ws), sessionID, m.continueLast),
		ws:      ws,
		cleanup: cleanup,
	}
}

func (m *splashModel) ViewModel() *ui.UI {
	return m.model
}

func (m *splashModel) Subscribe(program *tea.Program) {
	m.program = program
	if m.ws != nil {
		go m.ws.Subscribe(program)
	}
}

func (m *splashModel) Shutdown() {
	if m.cleanup != nil {
		m.cleanup()
	}
}

func (m *splashModel) Err() error {
	return m.initializationErr
}

var (
	_ tea.Model = (*splashModel)(nil)
	_           = fmt.Sprintf
	_ uv.Environ
	_ = session.HashID
)
