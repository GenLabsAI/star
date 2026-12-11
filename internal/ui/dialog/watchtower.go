package dialog

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/crush/internal/watchtower"
	"github.com/charmbracelet/crush/internal/workspace"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/dustin/go-humanize"
)

// WatchtowerID is the identifier for the watchtower dialog.
const WatchtowerID = "watchtower"

// The screen refreshes on its own, with no key pressed. Two seconds is
// quick enough to read as live and slow enough that the account API is
// not hammered by a screen left open all day.
const (
	watchtowerRefreshInterval = 2 * time.Second
	watchtowerMinWidth        = 46
	watchtowerMaxWidth        = 120
	watchtowerMargin          = 6
	// watchtowerStripeBlocks is the width of the per-session activity
	// strip; each block is one of the newest events.
	watchtowerStripeBlocks = 12
	// watchtowerMaxHelpers is how many helper rows a session shows before
	// it summarises the rest.
	watchtowerMaxHelpers = 4
)

// Watchtower shows every session in the account, here and in the cloud,
// with what each is doing and the helpers it spawned. It reads the
// account's threads, runs and events; a session on another machine stays
// readable but is not opened from here.
type Watchtower struct {
	com *common.Common
	svc *watchtower.Service

	snap     watchtower.Snapshot
	loaded   bool
	selected int
	offset   int
	detail   bool

	loading bool
	err     string

	width  int
	height int
	help   help.Model

	keyMap struct {
		Up     key.Binding
		Down   key.Binding
		Open   key.Binding
		Close  key.Binding
		Back   key.Binding
		Detail key.Binding
	}
}

var _ Dialog = (*Watchtower)(nil)

// watchtowerLocal adapts the workspace to what the screen reads locally.
type watchtowerLocal struct {
	ws workspace.Workspace
}

func (l watchtowerLocal) ListSessions(ctx context.Context) ([]session.Session, error) {
	return l.ws.ListSessions(ctx)
}

func (l watchtowerLocal) Busy(sessionID string) bool {
	return l.ws.AgentIsReady() && l.ws.AgentIsSessionBusy(sessionID)
}

// NewWatchtower builds the screen over this machine and the account.
func NewWatchtower(com *common.Common) *Watchtower {
	machine, _ := os.Hostname()
	cursors := ""
	if cfg := com.Config(); cfg != nil && cfg.Options != nil {
		cursors = filepath.Join(cfg.Options.DataDirectory, "threads")
	}
	var local watchtower.Local
	if com.Workspace != nil {
		local = watchtowerLocal{ws: com.Workspace}
	}
	return newWatchtower(com, watchtower.New(watchtower.AccountFromEnv(), local, machine, cursors))
}

// newWatchtower builds the screen over a given service, for tests.
func newWatchtower(com *common.Common, svc *watchtower.Service) *Watchtower {
	w := &Watchtower{com: com, svc: svc, loading: true}
	w.help = help.New()
	w.help.Styles = com.Styles.DialogHelpStyles()
	w.keyMap.Up = upDownKey("choose")
	w.keyMap.Down = w.keyMap.Up
	w.keyMap.Open = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open"))
	w.keyMap.Detail = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "read"))
	w.keyMap.Back = escKey("back")
	w.keyMap.Close = CloseKey
	return w
}

// ID implements Dialog.
func (w *Watchtower) ID() string { return WatchtowerID }

// Start kicks the first refresh and the ticker that keeps the screen
// live. It is called once when the dialog opens.
func (w *Watchtower) Start() tea.Cmd {
	w.loading = true
	return w.refreshCmd()
}

// SetSnapshot installs data directly, for tests and screenshots.
func (w *Watchtower) SetSnapshot(snap watchtower.Snapshot) {
	w.snap = snap
	w.loaded = true
	w.loading = false
	w.clampSelection()
}

// Sessions exposes what is drawn, for tests.
func (w *Watchtower) Sessions() []watchtower.Session { return w.snap.Sessions }

func (w *Watchtower) tickCmd() tea.Cmd {
	return tea.Tick(watchtowerRefreshInterval, func(time.Time) tea.Msg {
		return watchtowerTickMsg{}
	})
}

func (w *Watchtower) refreshCmd() tea.Cmd {
	svc := w.svc
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return watchtowerSnapshotMsg{snap: svc.Refresh(ctx)}
	}
}

type watchtowerTickMsg struct{}

type watchtowerSnapshotMsg struct {
	snap watchtower.Snapshot
}

// HandleMsg implements Dialog.
func (w *Watchtower) HandleMsg(msg tea.Msg) Action {
	switch msg := msg.(type) {
	case watchtowerTickMsg:
		// One refresh at a time. The account can be slow, so the next
		// tick waits instead of piling requests on the same lock.
		if w.loading {
			return ActionCmd{w.tickCmd()}
		}
		w.loading = true
		return ActionCmd{w.refreshCmd()}
	case watchtowerSnapshotMsg:
		w.snap = msg.snap
		w.loaded = true
		w.loading = false
		w.err = msg.snap.AccountErr
		w.clampSelection()
		// The tick chain follows the data, so it can never stall behind a
		// request that is still in flight.
		return ActionCmd{w.tickCmd()}
	case tea.KeyPressMsg:
		return w.handleKey(msg)
	}
	return nil
}

func (w *Watchtower) handleKey(msg tea.KeyPressMsg) Action {
	switch {
	case key.Matches(msg, w.keyMap.Close):
		return ActionClose{}
	case key.Matches(msg, w.keyMap.Back):
		if w.detail {
			w.detail = false
			return nil
		}
		return ActionClose{}
	case key.Matches(msg, w.keyMap.Up):
		w.move(-1)
	case msg.String() == "k":
		w.move(-1)
	case key.Matches(msg, w.keyMap.Down):
		w.move(1)
	case msg.String() == "j":
		w.move(1)
	case key.Matches(msg, w.keyMap.Open):
		return w.openSelected()
	}
	return nil
}

func (w *Watchtower) move(delta int) {
	if len(w.snap.Sessions) == 0 {
		return
	}
	w.selected = max(0, min(len(w.snap.Sessions)-1, w.selected+delta))
	w.detail = false
}

func (w *Watchtower) clampSelection() {
	if len(w.snap.Sessions) == 0 {
		w.selected = 0
		w.detail = false
		return
	}
	w.selected = max(0, min(len(w.snap.Sessions)-1, w.selected))
}

// openSelected goes to the conversation when this machine owns it. A
// session on another machine has no local session to load, so enter
// stays on the screen and opens its recent transcript instead.
func (w *Watchtower) openSelected() Action {
	if w.selected < 0 || w.selected >= len(w.snap.Sessions) {
		return nil
	}
	row := w.snap.Sessions[w.selected]
	if row.LocalSessionID == "" {
		w.detail = !w.detail
		return nil
	}
	return ActionSelectSession{Session: session.Session{ID: row.LocalSessionID, Title: row.Title}}
}

// Draw implements [Dialog].
func (w *Watchtower) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := w.com.Styles
	frame := t.Dialog.View.GetHorizontalFrameSize()
	w.width = max(watchtowerMinWidth, min(watchtowerMaxWidth, area.Dx()-frame-watchtowerMargin))
	// One spare column keeps a styled row from wrapping at the frame.
	innerWidth := w.width - frame - 6
	w.height = max(10, area.Dy()-4)
	DrawCenter(scr, area, w.dialogContent(innerWidth))
	return nil
}

// dialogContent lays out the title, summary, rows and help.
func (w *Watchtower) dialogContent(innerWidth int) string {
	t := w.com.Styles
	rc := NewRenderContext(t, w.width)
	rc.Title = "Watchtower"
	rc.TitleInfo = "  " + w.summaryText()
	rc.Gap = 0

	rc.AddPart(w.ruleLine(innerWidth))

	rows, offset := w.visibleRows(innerWidth)
	w.offset = offset
	if len(rows) == 0 {
		rc.AddPart(w.emptyText(innerWidth))
	} else {
		rc.AddPart(strings.Join(rows, "\n"))
	}
	if w.detail {
		if row, ok := w.selectedRow(); ok {
			rc.AddPart("")
			rc.AddPart(w.detailView(row, innerWidth))
		}
	}
	if w.err != "" && w.loaded {
		rc.AddPart(t.Dialog.SecondaryText.Width(innerWidth).Padding(0, 1).Render(
			"Account records could not be read just now: " + ansi.Truncate(w.err, max(0, innerWidth-50), "…")))
	}
	rc.Help = renderDialogHelp(t, &w.help, w, innerWidth)
	return rc.Render()
}

func (w *Watchtower) summaryText() string {
	summary := w.snap
	counts := map[watchtower.State]int{}
	for _, row := range summary.Sessions {
		counts[row.State]++
	}
	var parts []string
	if counts[watchtower.StateRunning] > 0 {
		parts = append(parts, w.stateStyle(watchtower.StateRunning).Render(
			plural(counts[watchtower.StateRunning], "running")))
	}
	if counts[watchtower.StateWaiting] > 0 {
		parts = append(parts, w.stateStyle(watchtower.StateWaiting).Render(
			plural(counts[watchtower.StateWaiting], "waiting")))
	}
	if total := len(summary.Sessions); total > 0 {
		parts = append(parts, w.com.Styles.Dialog.SecondaryText.Render(
			plural(total, "session")))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, w.com.Styles.Dialog.SecondaryText.Render(" · "))
}

func (w *Watchtower) ruleLine(innerWidth int) string {
	t := w.com.Styles
	width := max(0, innerWidth-t.Dialog.List.GetHorizontalFrameSize())
	line := ""
	if width > 0 {
		line = strings.Repeat("─", width)
	}
	return t.Dialog.List.Render(t.Dialog.SecondaryText.Render(line))
}

func (w *Watchtower) emptyText(innerWidth int) string {
	t := w.com.Styles
	msg := "Nothing is running right now."
	if !w.loaded {
		msg = "Reading your sessions…"
	} else if !w.snap.SignedIn {
		msg = "No session on this machine has run yet. Sign in and start a session to see it here."
	}
	return t.Dialog.SecondaryText.
		Width(max(1, innerWidth-2)).
		Padding(1, 1).
		Render(msg)
}

func (w *Watchtower) selectedRow() (watchtower.Session, bool) {
	if w.selected < 0 || w.selected >= len(w.snap.Sessions) {
		return watchtower.Session{}, false
	}
	return w.snap.Sessions[w.selected], true
}

// visibleRows renders the sessions that fit the screen and reports the
// window offset, keeping the selected session in view.
func (w *Watchtower) visibleRows(innerWidth int) ([]string, int) {
	budget := max(3, w.height-6)
	lines := make([]string, 0, len(w.snap.Sessions)*3)
	selectedStart, selectedEnd := 0, 0
	for i, row := range w.snap.Sessions {
		start := len(lines)
		lines = append(lines, w.sessionLines(i, row, innerWidth)...)
		if i == w.selected {
			selectedStart = start
			selectedEnd = len(lines)
		}
	}
	if len(lines) == 0 {
		return nil, 0
	}
	offset := w.offset
	if selectedStart < offset {
		offset = selectedStart
	}
	if selectedEnd > offset+budget {
		offset = selectedEnd - budget
	}
	maxOffset := max(0, len(lines)-budget)
	offset = max(0, min(offset, maxOffset))
	end := min(len(lines), offset+budget)
	return lines[offset:end], offset
}

// sessionLines renders one session: its headline, what it was asked,
// and the helpers it spawned.
func (w *Watchtower) sessionLines(index int, row watchtower.Session, innerWidth int) []string {
	if innerWidth <= 0 {
		return nil
	}
	selected := index == w.selected
	style := w.com.Styles.Dialog.NormalItem
	if selected {
		style = w.com.Styles.Dialog.SelectedItem
	}

	dot := w.stateGlyph(row.State)
	dotWidth := lipgloss.Width(dot)
	place := w.placeText(row, max(10, innerWidth/3))
	// The title takes what is left after the marker, the glyph and the
	// place, so the row never wraps.
	budget := innerWidth - (dotWidth + 3) - lipgloss.Width(place) - 1
	title := ansi.Truncate(firstText(row.Title, "Untitled Session"), max(8, budget), "…")
	lead := " " + dot + " " + title
	// One column is the marker that replaces the leading space.
	gap := strings.Repeat(" ", max(0, innerWidth-1-lipgloss.Width(lead)-lipgloss.Width(place)))
	marker := " "
	// The row adds its own marker and spacing. The item style carries one
	// column of padding on each side, which would push the right end past
	// the frame and cut the last letters of the place text.
	titleStyle := style.Padding(0)
	if selected {
		marker = "▌"
		titleStyle = lipgloss.NewStyle().Bold(true).Underline(true)
	}
	headline := w.stateStyle(row.State).Render(marker) + w.stateStyle(row.State).Render(" ") + dot +
		w.stateStyle(row.State).Render(" ") + titleStyle.Render(title) + gap + place
	headline = ansi.Truncate(headline, innerWidth, "")

	fallback := "no prompt on the account yet"
	if row.State == watchtower.StateRunning || row.State == watchtower.StateWaiting || row.State == watchtower.StateStarting {
		fallback = "waiting for its first prompt"
	}
	prompt := ansi.Truncate(firstText(row.Prompt, fallback), max(8, innerWidth-6), "…")
	promptLine := w.com.Styles.Dialog.SecondaryText.Render("    " + prompt)
	if stripe := w.stripe(row); stripe != "" {
		if pw := lipgloss.Width(promptLine); pw+1+lipgloss.Width(stripe) <= innerWidth {
			promptLine += " " + stripe
		}
	}
	promptLine = ansi.Truncate(promptLine, innerWidth, "")
	out := []string{headline, promptLine}
	out = append(out, w.helperLines(row, innerWidth)...)
	return out
}

// helperLines renders the agents a session spawned, indented under it.
func (w *Watchtower) helperLines(row watchtower.Session, innerWidth int) []string {
	if len(row.Helpers) == 0 {
		return nil
	}
	t := w.com.Styles
	shown := min(len(row.Helpers), watchtowerMaxHelpers)
	out := make([]string, 0, shown+1)
	for _, helper := range row.Helpers[:shown] {
		glyph := w.stateGlyph(helper.State)
		state := w.stateStyle(helper.State).Render(string(helper.State))
		name := ansi.Truncate(firstText(helper.Name, "helper"), max(4, innerWidth-34), "…")
		line := t.Dialog.SecondaryText.Render("      └ ") + glyph + " " +
			t.Dialog.NormalItem.Render(name) + "  " + state
		out = append(out, ansi.Truncate(line, innerWidth, ""))
	}
	if extra := len(row.Helpers) - shown; extra > 0 {
		out = append(out, t.Dialog.SecondaryText.Render(
			"      └ "+plural(extra, "more helper")))
	}
	return out
}

// detailView shows the newest transcript lines of a session that lives
// on another machine, so it stays readable without opening it.
func (w *Watchtower) detailView(row watchtower.Session, innerWidth int) string {
	t := w.com.Styles
	where := w.placeText(row, max(10, innerWidth/2))

	head := t.Dialog.PrimaryText.Render(" " + row.Title + "  ")
	head += t.Dialog.SecondaryText.Render("· " + where + " · read-only")
	lines := []string{head}
	if row.Model != "" {
		lines = append(lines, t.Dialog.SecondaryText.Render("   model "+row.Model))
	}
	if len(row.Recent) == 0 {
		lines = append(lines, t.Dialog.SecondaryText.Render("   No transcript on the account yet."))
	}
	limit := min(6, len(row.Recent))
	for i := limit - 1; i >= 0; i-- {
		event := row.Recent[i]
		text := ansi.Truncate(strings.TrimSpace(event.Text), max(8, innerWidth-10), "…")
		lines = append(lines, t.Dialog.SecondaryText.Render("   "+text))
	}
	return strings.Join(lines, "\n")
}

// placeText names where a session lives, then its model and when it
// last did something. Details that do not fit the budget are dropped,
// so a long machine name never wraps the row.
func (w *Watchtower) placeText(row watchtower.Session, budget int) string {
	t := w.com.Styles
	where := row.Machine
	switch {
	case row.Source == "cloud":
		where = "cloud"
	case row.OnThisMachine() || row.Machine == w.snap.Machine:
		where = "this machine"
	}
	if where == "" {
		where = row.Source
	}
	parts := []string{where}
	if row.Model != "" {
		parts = append(parts, row.Model)
	}
	if !row.LastActivity.IsZero() {
		parts = append(parts, ago(row.LastActivity))
	}
	for len(parts) > 1 && lipgloss.Width(strings.Join(parts, " · ")) > budget {
		parts = parts[:len(parts)-1]
	}
	return t.Dialog.SecondaryText.Render(ansi.Truncate(strings.Join(parts, " · "), budget, "…"))
}

// stripe is the small activity chart beside a session: the newest events
// as blocks, tallest and brightest for the most recent.
func (w *Watchtower) stripe(row watchtower.Session) string {
	n := min(len(row.Recent), watchtowerStripeBlocks)
	if n == 0 {
		return ""
	}
	blocks := []rune("▁▂▃▄▅▆▇█")
	var sb strings.Builder
	for i := n - 1; i >= 0; i-- {
		height := 2 + (n-1-i)*6/max(1, n)
		block := string(blocks[min(len(blocks)-1, height)])
		sb.WriteString(w.stateStyle(row.State).Render(block))
	}
	return sb.String()
}

func (w *Watchtower) stateStyle(state watchtower.State) lipgloss.Style {
	t := w.com.Styles
	switch state {
	case watchtower.StateRunning:
		return t.Dialog.TitleAccent
	case watchtower.StateWaiting:
		return lipgloss.NewStyle().Foreground(t.ANSI[3])
	case watchtower.StateFailed:
		return t.Dialog.TitleError
	case watchtower.StateDone:
		return lipgloss.NewStyle().Foreground(t.ANSI[2])
	case watchtower.StateStopped:
		return t.Dialog.SecondaryText
	}
	return t.Dialog.SecondaryText
}

// stateGlyph marks a state with a glyph the terminal already uses
// elsewhere, in the state's colour.
func (w *Watchtower) stateGlyph(state watchtower.State) string {
	glyphs := map[watchtower.State]string{
		watchtower.StateRunning:  styles.ToolPending,
		watchtower.StateWaiting:  styles.RadioOff,
		watchtower.StateStarting: styles.TodoPendingIcon,
		watchtower.StateDone:     styles.ToolSuccess,
		watchtower.StateFailed:   styles.ToolError,
		watchtower.StateStopped:  "–",
	}
	glyph := glyphs[state]
	if glyph == "" {
		glyph = "·"
	}
	return w.stateStyle(state).Render(glyph)
}

// ShortHelp implements [help.KeyMap].
func (w *Watchtower) ShortHelp() []key.Binding {
	if w.detail {
		return []key.Binding{w.keyMap.Up, w.keyMap.Back, w.keyMap.Close}
	}
	return []key.Binding{w.keyMap.Open, w.keyMap.Close, w.keyMap.Up}
}

// FullHelp implements [help.KeyMap].
func (w *Watchtower) FullHelp() [][]key.Binding {
	return [][]key.Binding{w.ShortHelp()}
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return itoa(n) + " " + word + "s"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

func firstText(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// ago renders how long ago an event happened, in the same words the
// session list uses.
func ago(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return humanize.Time(t)
}
