package model

import (
	"context"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/ui/util"
)

// queuedPromptRemovedMsg reports the result of removing one queued prompt.
// edit says the user wants its text back in the editor to change it.
type queuedPromptRemovedMsg struct {
	sessionID string
	prompt    string
	edit      bool
	err       error
}

// queueListFocused reports whether the expanded queue list has the keys:
// the panel is open on the queue section, the editor does not hold focus,
// and there is something to act on.
func (m *UI) queueListFocused() bool {
	if m.state != uiChat || !m.hasSession() || m.focus == uiFocusEditor || m.promptQueue.Shown() == 0 {
		return false
	}
	panels := m.pillPanels()
	open := m.openPanel(panels)
	return open >= 0 && panels[open].kind == pillQueue
}

// handleQueueListKey moves the selection or acts on the selected queued
// prompt. It reports whether it consumed the key.
func (m *UI) handleQueueListKey(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if !m.queueListFocused() {
		return false, nil
	}
	m.clampQueueSelection()
	switch {
	case key.Matches(msg, m.keyMap.Chat.Up):
		m.moveQueueSelection(-1)
		return true, nil
	case key.Matches(msg, m.keyMap.Chat.Down):
		m.moveQueueSelection(1)
		return true, nil
	case key.Matches(msg, m.keyMap.Chat.QueueRemove):
		return true, m.removeQueuedPrompt(m.queueSelected, false)
	case key.Matches(msg, m.keyMap.Chat.QueueEdit):
		return true, m.removeQueuedPrompt(m.queueSelected, true)
	}
	return false, nil
}

// clampQueueSelection keeps the selected row inside the list.
func (m *UI) clampQueueSelection() {
	shown := m.promptQueue.Shown()
	if shown == 0 {
		m.queueSelected = 0
		return
	}
	m.queueSelected = min(max(m.queueSelected, 0), shown-1)
}

// moveQueueSelection moves the highlight by dir rows.
func (m *UI) moveQueueSelection(dir int) {
	m.queueSelected += dir
	m.clampQueueSelection()
}

// removeQueuedPrompt removes the queued prompt at index. With edit, the
// prompt's text goes back into the editor so the user can change it and
// send it again.
func (m *UI) removeQueuedPrompt(index int, edit bool) tea.Cmd {
	if index < 0 || index >= len(m.promptQueue.fetched) {
		// A prompt still being submitted is not on the server yet, so
		// there is nothing safe to remove by position.
		return util.ReportInfo("This message is still being queued, one moment...")
	}
	sessionID := m.currentSessionID()
	return func() tea.Msg {
		prompt, err := m.com.Workspace.AgentRemoveQueuedPrompt(context.Background(), sessionID, index)
		return queuedPromptRemovedMsg{sessionID: sessionID, prompt: prompt, edit: edit, err: err}
	}
}

// applyQueuedPromptRemoved refreshes the queue after a removal and, for an
// edit, hands the text back to the editor.
func (m *UI) applyQueuedPromptRemoved(msg queuedPromptRemovedMsg) []tea.Cmd {
	if msg.sessionID != "" && msg.sessionID != m.currentSessionID() {
		return nil
	}
	var cmds []tea.Cmd
	m.invalidatePromptQueue()
	if cmd := m.dispatchPromptQueueRefresh(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if msg.err != nil {
		cmds = append(cmds, util.ReportError(msg.err))
		return cmds
	}
	m.clampQueueSelection()
	m.updateLayoutAndSize()
	if !msg.edit {
		cmds = append(cmds, util.ReportInfo("Removed the queued message."))
		return cmds
	}
	prevHeight := m.textarea.Height()
	switch {
	case m.textarea.Value() == "":
		m.textarea.SetValue(msg.prompt)
	default:
		m.textarea.InsertString("\n\n" + msg.prompt)
	}
	m.focus = uiFocusEditor
	m.textarea.Focus()
	if cmd := m.handleTextareaHeightChange(prevHeight); cmd != nil {
		cmds = append(cmds, cmd)
	}
	cmds = append(cmds, util.ReportInfo("Queued message moved to the editor: change it, then send it again."))
	return cmds
}
