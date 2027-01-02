package dialog

import (
	"context"
	"image"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/list"
	"github.com/charmbracelet/crush/internal/ui/util"
	uv "github.com/charmbracelet/ultraviolet"
)

// SessionsID is the identifier for the session selector dialog.
const SessionsID = "session"

// sessionInfoMaxPercent is the most of a row a timestamp may take before timestamps are hidden.
const sessionInfoMaxPercent = 35

const sessionDoubleClickThreshold = 400 * time.Millisecond

// sessionBusyRefreshInterval throttles re-probing which sessions still have a
// run in flight while the dialog is open. The spinner ticks roughly ten times
// a second, which is far too often for a workspace probe (an HTTP round-trip
// in client/server mode).
const sessionBusyRefreshInterval = time.Second

type sessionsMode uint8

// Possible modes a session item can be in
const (
	sessionsModeNormal sessionsMode = iota
	sessionsModeDeleting
	sessionsModeUpdating
)

// Session is a session selector dialog.
type Session struct {
	com      *common.Common
	help     help.Model
	list     *list.FilterableList
	input    textinput.Model
	entries  []SessionEntry
	showTeam bool
	needsYou []string // IDs of the sessions that wait for the user
	loading  bool

	// busySpinner animates the braille indicator drawn left of the title for
	// sessions with a run in flight, including a yeehaw session still
	// working in the background.
	busySpinner spinner.Model

	// lastBusyRefresh throttles re-probing the sessions drawn as busy.
	lastBusyRefresh time.Time

	sessionsMode        sessionsMode
	bodyArea            image.Rectangle
	scrolledToSelection bool
	lastClickTime       time.Time
	lastClickID         string

	keyMap struct {
		Select        key.Binding
		Next          key.Binding
		Previous      key.Binding
		UpDown        key.Binding
		Delete        key.Binding
		Rename        key.Binding
		ConfirmRename key.Binding
		CancelRename  key.Binding
		ConfirmDelete key.Binding
		CancelDelete  key.Binding
		ToggleTeam    key.Binding
		Close         key.Binding
	}
}

var _ Dialog = (*Session)(nil)

// NewSessionsLoading creates a Session dialog that shows it is loading
// until [Session.Load] fills it.
func NewSessionsLoading(com *common.Common) *Session {
	s := new(Session)
	s.sessionsMode = sessionsModeNormal
	s.com = com
	s.loading = true
	s.busySpinner = spinner.New(spinner.WithSpinner(spinner.MiniDot))

	help := help.New()
	help.Styles = com.Styles.DialogHelpStyles()

	s.help = help
	s.list = list.NewFilterableList()
	s.list.Focus()

	s.input = textinput.New()
	s.input.SetVirtualCursor(false)
	s.input.Placeholder = "Enter session name"
	s.input.SetStyles(com.Styles.TextInput)
	s.input.Focus()

	s.keyMap.Select = key.NewBinding(
		key.WithKeys("enter", "tab", "ctrl+y"),
		key.WithHelp("enter", "open"),
	)
	s.keyMap.Next = key.NewBinding(
		key.WithKeys("down", "ctrl+n"),
		key.WithHelp("↓", "next item"),
	)
	s.keyMap.Previous = key.NewBinding(
		key.WithKeys("up", "ctrl+p"),
		key.WithHelp("↑", "previous item"),
	)
	s.keyMap.UpDown = upDownKey("choose")
	s.keyMap.Delete = key.NewBinding(
		key.WithKeys("ctrl+x"),
		key.WithHelp("ctrl+x", "delete"),
	)
	s.keyMap.Rename = key.NewBinding(
		key.WithKeys("ctrl+r"),
		key.WithHelp("ctrl+r", "rename"),
	)
	s.keyMap.ConfirmRename = key.NewBinding(
		key.WithKeys("enter"),
		key.WithHelp("enter", "confirm"),
	)
	s.keyMap.CancelRename = cancelKey
	s.keyMap.ConfirmDelete = key.NewBinding(
		key.WithKeys("y", "enter"),
		key.WithHelp("y", "delete"),
	)
	s.keyMap.CancelDelete = key.NewBinding(
		key.WithKeys("n", "esc"),
		key.WithHelp("n", "cancel"),
	)
	s.keyMap.ToggleTeam = key.NewBinding(
		key.WithKeys("ctrl+t"),
		key.WithHelp("ctrl+t", "team threads"),
	)
	s.keyMap.Close = CloseKey

	return s
}

// Load shows sessions, with the cursor on the selected one, and keeps any
// filter typed while they loaded. It marks the sessions in needsYou.
func (s *Session) Load(sessions []session.Session, selectedSessionID string, needsYou []string) {
	entries := make([]SessionEntry, len(sessions))
	for i, sess := range sessions {
		entries[i] = SessionEntry{Session: sess, Location: "this device"}
	}
	s.LoadEntries(entries, selectedSessionID, needsYou...)
}

// LoadEntries shows merged session list rows, with the cursor on the
// selected one, and keeps any filter typed while they loaded. It marks the
// sessions in needsYou.
func (s *Session) LoadEntries(entries []SessionEntry, selectedSessionID string, needsYou ...string) {
	s.loading = false
	s.entries = entries
	s.needsYou = needsYou
	s.setListItems(s.sessionsMode)
	// Draw scrolls the selected session into view from the top.
	s.list.ScrollToTop()
	s.scrolledToSelection = false
	if query := s.input.Value(); query != "" {
		s.list.SetFilter(query)
		s.list.SetSelected(0)
		return
	}
	selected := 0
	for i, entry := range entries {
		if entry.Session.ID == selectedSessionID {
			selected = i
			break
		}
	}
	s.list.SetSelected(selected)
}

// ID implements Dialog.
func (s *Session) ID() string {
	return SessionsID
}

// HandleMsg implements Dialog.
func (s *Session) HandleMsg(msg tea.Msg) Action {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch s.sessionsMode {
		case sessionsModeDeleting:
			switch {
			case key.Matches(msg, s.keyMap.ConfirmDelete):
				action := s.confirmDeleteSession()
				s.setListItems(sessionsModeNormal)
				s.list.ScrollToSelected()
				return action
			case key.Matches(msg, s.keyMap.CancelDelete):
				s.sessionsMode = sessionsModeNormal
				s.setListItems(sessionsModeNormal)
			}
		case sessionsModeUpdating:
			switch {
			case key.Matches(msg, s.keyMap.ConfirmRename):
				action := s.confirmRenameSession()
				s.setListItems(sessionsModeNormal)
				return action
			case key.Matches(msg, s.keyMap.CancelRename):
				s.sessionsMode = sessionsModeNormal
				s.setListItems(sessionsModeNormal)
			default:
				item := s.list.SelectedItem()
				if item == nil {
					return nil
				}
				if sessionItem, ok := item.(*SessionItem); ok {
					return ActionCmd{sessionItem.HandleInput(msg)}
				}
			}
		default:
			switch {
			case key.Matches(msg, s.keyMap.Close):
				return ActionClose{}
			case key.Matches(msg, s.keyMap.ToggleTeam):
				s.showTeam = !s.showTeam
				s.setListItems(s.sessionsMode)
				if query := s.input.Value(); query != "" {
					s.list.SetFilter(query)
				}
				s.list.ScrollToSelected()
				return nil
			case key.Matches(msg, s.keyMap.Rename):
				// Nothing to rename when the filter matches no session, and a
				// cloud or team thread not on this device has no local row.
				if item := s.selectedSessionItem(); item == nil || item.accountThread != nil {
					break
				}
				s.sessionsMode = sessionsModeUpdating
				s.setListItems(sessionsModeUpdating)
			case key.Matches(msg, s.keyMap.Delete):
				if item := s.selectedSessionItem(); item == nil || item.accountThread != nil {
					break
				}
				if s.isCurrentSessionBusy() {
					return ActionCmd{util.ReportWarn("Agent is busy, please wait...")}
				}
				s.sessionsMode = sessionsModeDeleting
				s.setListItems(sessionsModeDeleting)
			case key.Matches(msg, s.keyMap.Previous):
				s.list.Focus()
				if s.list.IsSelectedFirst() {
					s.list.SelectLast()
				} else {
					s.list.SelectPrev()
				}
				s.list.ScrollToSelected()
			case key.Matches(msg, s.keyMap.Next):
				s.list.Focus()
				if s.list.IsSelectedLast() {
					s.list.SelectFirst()
				} else {
					s.list.SelectNext()
				}
				s.list.ScrollToSelected()
			case key.Matches(msg, s.keyMap.Select):
				if item := s.list.SelectedItem(); item != nil {
					sessionItem := item.(*SessionItem)
					return ActionSelectSession{Session: sessionItem.Session, AccountThread: sessionItem.accountThread}
				}
			default:
				prevValue := s.input.Value()
				var cmd tea.Cmd
				s.input, cmd = s.input.Update(msg)
				value := s.input.Value()
				if value != prevValue {
					s.list.SetFilter(value)
					s.list.ScrollToTop()
					s.list.SetSelected(0)
				}
				return ActionCmd{cmd}
			}
		}
	case spinner.TickMsg:
		// Animate the busy indicator and, at most once a second, re-probe the
		// sessions still marked busy so a finished background run stops
		// drawing its spinner. The chain stops once nothing is busy, so an
		// idle session list does no work at all.
		var cmd tea.Cmd
		s.busySpinner, cmd = s.busySpinner.Update(msg)
		s.applyBusyGlyph()
		ids := s.busySessionIDs()
		if len(ids) == 0 {
			return nil
		}
		if now := time.Now(); s.lastBusyRefresh.IsZero() || now.Sub(s.lastBusyRefresh) >= sessionBusyRefreshInterval {
			s.lastBusyRefresh = now
			return ActionCmd{tea.Batch(cmd, s.busyProbeCmd(ids))}
		}
		return ActionCmd{cmd}
	case sessionsBusyMsg:
		// Apply a probe made off the Update goroutine. Only the sessions it
		// asked about are touched, and one that went idle loses its spinner
		// right away.
		for _, item := range s.list.FilteredItems() {
			it, ok := item.(*SessionItem)
			if !ok {
				continue
			}
			if busy, ok := msg.busy[it.ID()]; ok {
				it.SetBusy(busy)
			}
		}
		return nil
	case common.CoalescedWheelMsg:
		if image.Pt(msg.Mouse.X, msg.Mouse.Y).In(s.sessionListArea()) {
			s.list.ScrollBy(int(msg.DeltaY))
		}
	case tea.MouseClickMsg:
		return s.handleMouseClick(msg)
	case tea.PasteMsg:
		// Pasting only lands in the rename input; outside rename mode the
		// paste is not this dialog's to handle.
		if s.sessionsMode != sessionsModeUpdating {
			break
		}
		item := s.list.SelectedItem()
		if item == nil {
			return nil
		}
		if sessionItem, ok := item.(*SessionItem); ok {
			return ActionCmd{sessionItem.HandleInput(msg)}
		}
	}
	return nil
}

func (s *Session) handleMouseClick(msg tea.MouseClickMsg) Action {
	if msg.Button != tea.MouseLeft || s.sessionsMode != sessionsModeNormal {
		s.resetMouseClick()
		return nil
	}
	area := s.sessionListArea()
	area.Max.X = min(area.Max.X, area.Min.X+s.list.Width())
	point := image.Pt(msg.X, msg.Y)
	if !point.In(area) {
		s.resetMouseClick()
		return nil
	}
	index, _ := s.list.ItemIndexAtPosition(point.X-area.Min.X, point.Y-area.Min.Y)
	if index < 0 {
		s.resetMouseClick()
		return nil
	}
	sessionItem := s.list.ItemAt(index).(*SessionItem)
	now := time.Now()
	if s.lastClickID == sessionItem.ID() && now.Sub(s.lastClickTime) <= sessionDoubleClickThreshold {
		s.resetMouseClick()
		return ActionSelectSession{Session: sessionItem.Session, AccountThread: sessionItem.accountThread}
	}
	s.lastClickTime = now
	s.lastClickID = sessionItem.ID()
	s.list.SetSelected(index)
	return nil
}

func (s *Session) resetMouseClick() {
	s.lastClickTime = time.Time{}
	s.lastClickID = ""
}

// Cursor returns the cursor position relative to the dialog.
func (s *Session) Cursor() *tea.Cursor {
	return InputCursor(s.com.Styles, s.input.Cursor())
}

// Draw implements [Dialog].
func (s *Session) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := s.com.Styles
	f := newPickerFrame(t, area, defaultDialogMaxWidth, defaultDialogHeight, &s.input, &s.help, s)
	f.Title = "Sessions"
	var cur *tea.Cursor
	var renaming *SessionItem
	messageHeight := 0
	switch s.sessionsMode {
	case sessionsModeDeleting:
		f.TitleStyle = t.Dialog.Sessions.DeletingTitle
		f.TitleGradientFromColor = t.Dialog.Sessions.DeletingTitleGradientFromColor
		f.TitleGradientToColor = t.Dialog.Sessions.DeletingTitleGradientToColor
		f.ViewStyle = t.Dialog.Sessions.DeletingView
		f.AddPart(t.Dialog.Sessions.DeletingMessage.Render("Delete this session?"))
	case sessionsModeUpdating:
		f.TitleStyle = t.Dialog.Sessions.RenamingingTitle
		f.TitleGradientFromColor = t.Dialog.Sessions.RenamingTitleGradientFromColor
		f.TitleGradientToColor = t.Dialog.Sessions.RenamingTitleGradientToColor
		f.ViewStyle = t.Dialog.Sessions.RenamingView
		message := t.Dialog.Sessions.RenamingingMessage.Render("Rename this session?")
		f.AddPart(message)
		renaming = s.selectedSessionItem()
		if renaming == nil {
			s.bodyArea = image.Rectangle{}
			return nil
		}
		cur = renaming.Cursor()
		messageHeight = lipgloss.Height(message)
	default:
		f.addInput()
		cur = s.Cursor()
	}
	msg := emptyNoMatches
	switch {
	case s.loading:
		msg = "Loading sessions…"
	case len(s.entries) == 0:
		msg = "No sessions yet."
	case len(s.visibleEntries()) == 0:
		msg = "Team threads are hidden. Press ctrl+t to show them."
	}
	f.addList(s.list, len(s.list.FilteredItems()) == 0, msg, func(listWidth int) {
		applyInfoColumnVisibility(s.list.FilteredItems(), listWidth, sessionInfoMaxPercent)
		if !s.scrolledToSelection {
			s.scrolledToSelection = true
			s.list.ScrollToSelected()
		}
		if renaming != nil {
			start, end := s.list.VisibleItemIndices()
			cur = renameCursorOffset(t, cur, messageHeight, start, end, s.list.Selected())
		}
	})

	view := f.Render()
	s.bodyArea = f.listArea(area, view)
	DrawCenterCursor(scr, area, view, cur, t.Background)
	return cur
}

func (s *Session) sessionListArea() image.Rectangle {
	return s.bodyArea
}

func (s *Session) selectedSessionItem() *SessionItem {
	if item := s.list.SelectedItem(); item != nil {
		return item.(*SessionItem)
	}
	return nil
}

func (s *Session) confirmDeleteSession() Action {
	sessionItem := s.selectedSessionItem()
	s.sessionsMode = sessionsModeNormal
	if sessionItem == nil {
		return nil
	}

	s.removeSession(sessionItem.ID())
	return ActionCmd{s.deleteSessionCmd(sessionItem.ID())}
}

func (s *Session) removeSession(id string) {
	var newEntries []SessionEntry
	for _, entry := range s.entries {
		if entry.Session.ID == id {
			continue
		}
		newEntries = append(newEntries, entry)
	}
	s.entries = newEntries
}

func (s *Session) deleteSessionCmd(id string) tea.Cmd {
	return func() tea.Msg {
		err := s.com.Workspace.DeleteSession(context.TODO(), id)
		if err != nil {
			return util.NewErrorMsg(err)
		}
		return nil
	}
}

func (s *Session) confirmRenameSession() Action {
	sessionItem := s.selectedSessionItem()
	s.sessionsMode = sessionsModeNormal
	if sessionItem == nil {
		return nil
	}

	newTitle := strings.TrimSpace(sessionItem.InputValue())
	if newTitle == "" {
		return nil
	}
	session := sessionItem.Session
	session.Title = newTitle
	s.updateSession(session)
	return ActionCmd{s.renameSessionCmd(session.ID, newTitle)}
}

func (s *Session) updateSession(session session.Session) {
	for i := range s.entries {
		if s.entries[i].Session.ID == session.ID {
			s.entries[i].Session = session
			break
		}
	}
}

func (s *Session) renameSessionCmd(id, title string) tea.Cmd {
	return func() tea.Msg {
		_, err := s.com.Workspace.RenameSession(context.TODO(), id, title)
		if err != nil {
			return util.NewErrorMsg(err)
		}
		return nil
	}
}

func (s *Session) isSessionBusy(sessionID string) bool {
	if !s.com.Workspace.AgentIsReady() {
		return false
	}
	return s.com.Workspace.AgentIsSessionBusy(sessionID)
}

func (s *Session) isCurrentSessionBusy() bool {
	sessionItem := s.selectedSessionItem()
	if sessionItem == nil {
		return false
	}

	if !s.com.Workspace.AgentIsReady() {
		return false
	}

	return s.com.Workspace.AgentIsSessionBusy(sessionItem.ID())
}

// ShortHelp implements [help.KeyMap].
func (s *Session) ShortHelp() []key.Binding {
	switch s.sessionsMode {
	case sessionsModeDeleting:
		return []key.Binding{
			s.keyMap.ConfirmDelete,
			s.keyMap.CancelDelete,
		}
	case sessionsModeUpdating:
		return []key.Binding{
			s.keyMap.ConfirmRename,
			s.keyMap.CancelRename,
		}
	default:
		return dialogHelp(s.keyMap.Select, s.keyMap.Close, s.keyMap.UpDown, s.keyMap.Rename, s.keyMap.Delete, s.keyMap.ToggleTeam)
	}
}

// FullHelp implements [help.KeyMap].
func (s *Session) FullHelp() [][]key.Binding {
	m := [][]key.Binding{}
	slice := []key.Binding{
		s.keyMap.UpDown,
		s.keyMap.Rename,
		s.keyMap.Delete,
		s.keyMap.ToggleTeam,
		s.keyMap.Select,
		s.keyMap.Close,
	}

	switch s.sessionsMode {
	case sessionsModeDeleting:
		slice = []key.Binding{
			s.keyMap.ConfirmDelete,
			s.keyMap.CancelDelete,
		}
	case sessionsModeUpdating:
		slice = []key.Binding{
			s.keyMap.ConfirmRename,
			s.keyMap.CancelRename,
		}
	}
	for i := 0; i < len(slice); i += 4 {
		end := min(i+4, len(slice))
		m = append(m, slice[i:end])
	}
	return m
}

// setListItems rebuilds the list for the given mode, then re-applies the
// current busy frame so freshly built items do not flash a stale glyph.
func (s *Session) setListItems(mode sessionsMode) {
	items := sessionEntryItems(s.com.Styles, mode, s.isSessionBusy, s.visibleEntries())
	for _, item := range items {
		item := item.(*SessionItem)
		item.needsYou = slices.Contains(s.needsYou, item.Session.ID)
	}
	s.list.SetItems(items...)
	s.applyBusyGlyph()
}

// visibleEntries returns the rows the picker shows now. Team threads stay
// hidden until the user asks for them.
func (s *Session) visibleEntries() []SessionEntry {
	if s.showTeam {
		return s.entries
	}
	out := make([]SessionEntry, 0, len(s.entries))
	for _, entry := range s.entries {
		if entry.TeamThread {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// anyBusySession reports whether any listed session currently has a run in
// flight. It reads the flags captured when the items were built rather than
// probing the workspace, so the animation frame costs nothing.
func (s *Session) anyBusySession() bool {
	for _, item := range s.list.FilteredItems() {
		if it, ok := item.(*SessionItem); ok && it.busy {
			return true
		}
	}
	return false
}

// applyBusyGlyph pushes the current spinner frame into every listed item.
func (s *Session) applyBusyGlyph() {
	glyph := s.busySpinner.View()
	for _, item := range s.list.FilteredItems() {
		if it, ok := item.(*SessionItem); ok {
			it.SetBusyGlyph(glyph)
		}
	}
}

// StartBusySpinner starts the busy-indicator animation when at least one
// listed session has a run in flight. It returns nil when the list is idle,
// leaving the dialog completely static.
func (s *Session) StartBusySpinner() tea.Cmd {
	if !s.anyBusySession() {
		return nil
	}
	s.applyBusyGlyph()
	return s.busySpinner.Tick
}

// sessionsBusyMsg carries the result of an off-thread probe of which listed
// sessions still have a run in flight.
type sessionsBusyMsg struct {
	busy map[string]bool
}

// busySessionIDs lists the sessions currently drawn as busy.
func (s *Session) busySessionIDs() []string {
	var ids []string
	for _, item := range s.list.FilteredItems() {
		if it, ok := item.(*SessionItem); ok && it.Busy() {
			ids = append(ids, it.ID())
		}
	}
	return ids
}

// busyProbeCmd probes the workspace for the given sessions off the Update
// goroutine. It only reads: HandleMsg applies the result, so the model is
// never mutated inside a command.
func (s *Session) busyProbeCmd(ids []string) tea.Cmd {
	ws := s.com.Workspace
	return func() tea.Msg {
		busy := make(map[string]bool, len(ids))
		ready := ws.AgentIsReady()
		for _, id := range ids {
			busy[id] = ready && ws.AgentIsSessionBusy(id)
		}
		return sessionsBusyMsg{busy: busy}
	}
}
