package dialog

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/list"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/dustin/go-humanize"
	"github.com/rivo/uniseg"
	"github.com/sahilm/fuzzy"
)

// sameFuzzyMatch reports whether two fuzzy.Match values are
// observably equal. Because Match contains a slice (MatchedIndexes)
// it is not directly comparable with ==; we compare the scalar
// fields and then walk the indexes. The dialog list items use this
// to skip gratuitous version bumps when SetMatch reapplies the same
// match.
func sameFuzzyMatch(a, b fuzzy.Match) bool {
	return a.Str == b.Str &&
		a.Index == b.Index &&
		a.Score == b.Score &&
		slices.Equal(a.MatchedIndexes, b.MatchedIndexes)
}

// ListItem represents a selectable and searchable item in a dialog list.
type ListItem interface {
	list.FilterableItem
	list.Focusable
	list.MatchSettable

	// ID returns the unique identifier of the item.
	ID() string
}

// AccountThreadRef names the account thread a list row opens from the
// account when it has never run on this device. Team is set for a team
// thread. ReadOnly is set when the thread is a local run started on another
// device, so the chat view can show the read-only notice at open.
type AccountThreadRef struct {
	ThreadID string
	Team     string
	ReadOnly bool
}

// SessionEntry is one row of the merged session list. Location says where
// the thread lives: "this device", "cloud", or "team <name>".
// AccountThread is nil for a local session row.
type SessionEntry struct {
	Session       session.Session
	Location      string
	TeamThread    bool
	AccountThread *AccountThreadRef
}

// SessionItem wraps a [session.Session] to implement the [ListItem] interface.
type SessionItem struct {
	pickerRow
	session.Session
	t                *styles.Styles
	sessionsMode     sessionsMode
	updateTitleInput textinput.Model
	hideInfo         bool
	busy             bool
	busyGlyph        string
	location         string
	accountThread    *AccountThreadRef
	needsYou         bool // a run in the session waits for the user
}

var _ ListItem = &SessionItem{}

// Filter returns the filterable value of the session.
func (s *SessionItem) Filter() string {
	return s.Title
}

// ID returns the unique identifier of the session.
func (s *SessionItem) ID() string {
	return s.Session.ID
}

// InputValue returns the updated title value
func (s *SessionItem) InputValue() string {
	return s.updateTitleInput.Value()
}

// HandleInput forwards input message to the update title input
func (s *SessionItem) HandleInput(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	s.updateTitleInput, cmd = s.updateTitleInput.Update(msg)
	s.Bump()
	return cmd
}

// Cursor returns the cursor of the update title input
func (s *SessionItem) Cursor() *tea.Cursor {
	return s.updateTitleInput.Cursor()
}

// InfoText returns the secondary text shown on the right of the item.
func (s *SessionItem) InfoText() string {
	if s.needsYou {
		return "needs you"
	}
	return humanize.Time(time.Unix(s.UpdatedAt, 0))
}

// SetHideInfo controls whether the timestamp info column is shown. The
// dialog hides it uniformly when it would crowd the title.
func (s *SessionItem) SetHideInfo(v bool) {
	if s.hideInfo == v {
		return
	}
	s.hideInfo = v
	s.invalidate()
}

// Render returns the string representation of the session item.
func (s *SessionItem) Render(width int) string {
	info := s.InfoText()
	if s.hideInfo && !s.needsYou {
		info = ""
	}
	styles := ListItemStyles{
		ItemBlurred:     s.t.Dialog.NormalItem,
		ItemFocused:     s.t.Dialog.SelectedItem,
		InfoTextBlurred: s.t.Dialog.Sessions.InfoBlurred,
		InfoTextFocused: s.t.Dialog.Sessions.InfoFocused,
	}

	switch s.sessionsMode {
	case sessionsModeDeleting:
		styles.ItemBlurred = s.t.Dialog.Sessions.DeletingItemBlurred
		styles.ItemFocused = s.t.Dialog.Sessions.DeletingItemFocused
	case sessionsModeUpdating:
		styles.ItemBlurred = s.t.Dialog.Sessions.RenamingItemBlurred
		styles.ItemFocused = s.t.Dialog.Sessions.RenamingingItemFocused
		if s.focused {
			const cursorPadding = 1
			inputWidth := max(0, width-styles.ItemFocused.GetHorizontalFrameSize()-cursorPadding)
			s.updateTitleInput.SetWidth(inputWidth)
			s.updateTitleInput.Placeholder = s.Title
			return styles.ItemFocused.Render(common.TextInputView(s.updateTitleInput))
		}
	}

	title := s.Title
	if s.location != "" {
		title = "[" + s.location + "] " + title
	}
	return s.renderSessionRow(styles, title, info, width)
}

// busyText returns the styled busy glyph drawn left of the title, or "" when
// the session has no run in flight.
func (s *SessionItem) busyText(t ListItemStyles) string {
	if !s.busy {
		return ""
	}
	glyph := s.busyGlyph
	if glyph == "" {
		glyph = styles.SpinnerIcon
	}
	if s.focused {
		return t.InfoTextFocused.Render(glyph) + " "
	}
	return t.InfoTextBlurred.Render(glyph) + " "
}

// renderSessionRow renders a session row with the busy glyph to the left of
// the title. It mirrors [pickerRow.render] and puts the glyph in the cache
// key, so a new animation frame redraws the row.
func (s *SessionItem) renderSessionRow(t ListItemStyles, title, info string, width int) string {
	busyText := s.busyText(t)
	if busyText == "" {
		return s.render(t, title, info, width)
	}
	key := rowCacheKey{width: width, title: title, info: info + "\x00" + busyText}
	if s.cache.ok && s.cache.key == key {
		return s.cache.out
	}

	style := t.ItemBlurred
	if s.focused {
		style = t.ItemFocused
	}
	lineWidth := max(0, width-style.GetHorizontalFrameSize())
	busyWidth := lipgloss.Width(busyText)

	var infoText string
	var infoWidth int
	if len(info) > 0 {
		if maxInfo := lineWidth / 2; lipgloss.Width(info)+2 > maxInfo {
			info = ansi.Truncate(info, max(0, maxInfo-2), "…")
		}
		infoText = fmt.Sprintf(" %s ", info)
		if s.focused {
			infoText = t.InfoTextFocused.Render(infoText)
		} else {
			infoText = t.InfoTextBlurred.Render(infoText)
		}
		infoWidth = lipgloss.Width(infoText)
	}

	title = ansi.Truncate(title, max(0, lineWidth-infoWidth-busyWidth), "…")
	titleWidth := lipgloss.Width(title)
	gap := strings.Repeat(" ", max(0, lineWidth-titleWidth-infoWidth-busyWidth))
	content := title
	if len(s.m.MatchedIndexes) > 0 {
		var lastPos int
		parts := make([]string, 0)
		for _, rng := range matchedRanges(s.m.MatchedIndexes) {
			start, stop := bytePosToVisibleCharPos(title, rng)
			if start > lastPos {
				parts = append(parts, ansi.Cut(title, lastPos, start))
			}
			// NOTE: We're using [ansi.Style] here instead of [lipglosStyle]
			// because we can control the underline start and stop more
			// precisely via [ansi.AttrUnderline] and [ansi.AttrNoUnderline]
			// which only affect the underline attribute without interfering
			// with other style attributes.
			parts = append(
				parts,
				ansi.NewStyle().Underline(true).String(),
				ansi.Cut(title, start, stop+1),
				ansi.NewStyle().Underline(false).String(),
			)
			lastPos = stop + 1
		}
		if lastPos < ansi.StringWidth(title) {
			parts = append(parts, ansi.Cut(title, lastPos, ansi.StringWidth(title)))
		}
		content = strings.Join(parts, "")
	}

	content = style.Render(busyText + content + gap + infoText)
	s.cache = rowCache{key: key, out: content, ok: true}
	return content
}

// SetBusyGlyph sets the animated frame drawn left of the title while the
// session has a run in flight. Changing it invalidates the cached render so
// the list redraws the new frame.
func (s *SessionItem) SetBusyGlyph(glyph string) {
	if s.busyGlyph == glyph {
		return
	}
	s.busyGlyph = glyph
	s.invalidate()
}

// SetBusy updates whether the item shows a run in flight. Changing it
// invalidates the cached render, so a finished background run stops drawing a
// spinner immediately instead of at the next rebuild of the list.
func (s *SessionItem) SetBusy(busy bool) {
	if s.busy == busy {
		return
	}
	s.busy = busy
	s.invalidate()
}

// Busy reports whether the item currently shows a run in flight.
func (s *SessionItem) Busy() bool {
	return s.busy
}

// sessionItems takes a slice of [session.Session]s and convert them to a slice
// of [ListItem]s.
func sessionItems(t *styles.Styles, mode sessionsMode, isBusy func(string) bool, sessions ...session.Session) []list.FilterableItem {
	entries := make([]SessionEntry, len(sessions))
	for i, s := range sessions {
		entries[i] = SessionEntry{Session: s, Location: "this device"}
	}
	return sessionEntryItems(t, mode, isBusy, entries)
}

// sessionEntryItems turns merged session list rows into list items.
func sessionEntryItems(t *styles.Styles, mode sessionsMode, isBusy func(string) bool, entries []SessionEntry) []list.FilterableItem {
	items := make([]list.FilterableItem, len(entries))
	for i, entry := range entries {
		s := entry.Session
		item := &SessionItem{
			pickerRow:     newPickerRow(),
			Session:       s,
			t:             t,
			sessionsMode:  mode,
			location:      entry.Location,
			accountThread: entry.AccountThread,
		}
		if item.location == "" {
			item.location = "this device"
		}
		if isBusy != nil {
			item.busy = isBusy(s.ID)
		}
		if mode == sessionsModeUpdating {
			item.updateTitleInput = textinput.New()
			item.updateTitleInput.SetVirtualCursor(false)
			item.updateTitleInput.Prompt = ""
			item.updateTitleInput.SetStyles(sessionRenameInputStyles(t))
			item.updateTitleInput.SetValue(s.Title)
			item.updateTitleInput.Focus()
		}
		items[i] = item
	}
	return items
}

// sessionRenameInputStyles returns the styles of the input that renames a
// session.
func sessionRenameInputStyles(t *styles.Styles) textinput.Styles {
	inputStyle := t.TextInput
	inputStyle.Focused.Placeholder = t.Dialog.Sessions.RenamingPlaceholder
	return inputStyle
}

func matchedRanges(in []int) [][2]int {
	if len(in) == 0 {
		return [][2]int{}
	}
	current := [2]int{in[0], in[0]}
	if len(in) == 1 {
		return [][2]int{current}
	}
	var out [][2]int
	for i := 1; i < len(in); i++ {
		if in[i] == current[1]+1 {
			current[1] = in[i]
		} else {
			out = append(out, current)
			current = [2]int{in[i], in[i]}
		}
	}
	out = append(out, current)
	return out
}

func bytePosToVisibleCharPos(str string, rng [2]int) (int, int) {
	bytePos, byteStart, byteStop := 0, rng[0], rng[1]
	pos, start, stop := 0, 0, 0
	gr := uniseg.NewGraphemes(str)
	for byteStart > bytePos {
		if !gr.Next() {
			break
		}
		bytePos += len(gr.Str())
		pos += max(1, gr.Width())
	}
	start = pos
	for byteStop > bytePos {
		if !gr.Next() {
			break
		}
		bytePos += len(gr.Str())
		pos += max(1, gr.Width())
	}
	stop = pos
	return start, stop
}
