package dialog

import (
	"context"
	"fmt"
	"image/color"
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

// WatchtowerID is the identifier for the watchtower screen.
const WatchtowerID = "watchtower"

// The screen refreshes on its own, with no key pressed. Two seconds is
// quick enough to read as live and slow enough that the account API is
// not hammered by a screen left open all day. The animation tick is small
// so running glyphs and the age indicator stay alive between refreshes.
const (
	watchtowerRefreshInterval = 2 * time.Second
	watchtowerTickInterval    = 500 * time.Millisecond
	watchtowerMinCardWidth    = 36
	watchtowerCardGap         = 2
	watchtowerRowGap          = 1
	// watchtowerCardLines is the number of content lines in one card; the
	// border adds two more rows.
	watchtowerCardLines  = 6
	watchtowerCardHeight = watchtowerCardLines + 2
	watchtowerMaxHelpers = 2
	watchtowerTranscript = 30
)

var watchtowerSpinnerFrames = []string{"◐", "◓", "◑", "◒"}

// Watchtower is the whole-screen view of every agent that is running,
// waiting on a person, or finished and not yet opened. It reads the
// account's threads, runs and events, and this machine's sessions.
type Watchtower struct {
	com *common.Common
	svc *watchtower.Service

	snap     watchtower.Snapshot
	loaded   bool
	selected int
	topRow   int

	detail       bool
	detailRow    watchtower.Session
	detailScroll int

	loading     bool
	lastRefresh time.Time
	tickFrame   int
	err         string

	width  int
	height int
	help   help.Model

	keyMap struct {
		Move   key.Binding
		Open   key.Binding
		Close  key.Binding
		Back   key.Binding
		Scroll key.Binding
		Quit   key.Binding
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
	seenPath := ""
	if cfg := com.Config(); cfg != nil && cfg.Options != nil && cfg.Options.DataDirectory != "" {
		cursors = filepath.Join(cfg.Options.DataDirectory, "threads")
		seenPath = filepath.Join(cfg.Options.DataDirectory, "watchtower-seen.json")
	}
	var local watchtower.Local
	if com.Workspace != nil {
		local = watchtowerLocal{ws: com.Workspace}
	}
	return newWatchtower(com, watchtower.New(watchtower.AccountFromEnv(), local, machine, cursors, seenPath))
}

// newWatchtower builds the screen over a given service, for tests.
func newWatchtower(com *common.Common, svc *watchtower.Service) *Watchtower {
	w := &Watchtower{com: com, svc: svc, loading: true}
	w.help = help.New()
	w.help.Styles = com.Styles.DialogHelpStyles()
	w.keyMap.Move = key.NewBinding(
		key.WithKeys("up", "down", "left", "right", "h", "j", "k", "l"),
		key.WithHelp("←↑↓→", "move"),
	)
	w.keyMap.Open = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open"))
	w.keyMap.Close = CloseKey
	w.keyMap.Back = escKey("back")
	w.keyMap.Scroll = upDownKey("scroll")
	w.keyMap.Quit = key.NewBinding(key.WithKeys("q"), key.WithHelp("q", "close"))
	return w
}

// ID implements Dialog.
func (w *Watchtower) ID() string { return WatchtowerID }

// Start kicks the first refresh and the ticker that keeps the screen
// live. It is called once when the screen opens.
func (w *Watchtower) Start() tea.Cmd {
	w.loading = true
	w.lastRefresh = time.Now()
	return tea.Batch(w.refreshCmd(), w.tickCmd())
}

// SetSnapshot installs data directly, for tests and screenshots.
func (w *Watchtower) SetSnapshot(snap watchtower.Snapshot) {
	snap.Sessions = visibleSessions(snap.Sessions)
	w.snap = snap
	w.loaded = true
	w.loading = false
	w.err = snap.AccountErr
	w.lastRefresh = snap.At
	if w.lastRefresh.IsZero() {
		w.lastRefresh = time.Now()
	}
	w.clampSelection()
}

// Sessions exposes what is drawn, for tests.
func (w *Watchtower) Sessions() []watchtower.Session { return w.snap.Sessions }

func (w *Watchtower) tickCmd() tea.Cmd {
	return tea.Tick(watchtowerTickInterval, func(time.Time) tea.Msg {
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
		w.tickFrame++
		// One refresh at a time. The account can be slow, so the next
		// refresh waits instead of piling requests on the same lock.
		if !w.loading && time.Since(w.lastRefresh) >= watchtowerRefreshInterval {
			w.loading = true
			return ActionCmd{tea.Batch(w.tickCmd(), w.refreshCmd())}
		}
		return ActionCmd{w.tickCmd()}
	case watchtowerSnapshotMsg:
		snap := msg.snap
		snap.Sessions = visibleSessions(snap.Sessions)
		w.snap = snap
		w.loaded = true
		w.loading = false
		w.err = snap.AccountErr
		w.lastRefresh = time.Now()
		w.clampSelection()
		return nil
	case tea.KeyPressMsg:
		return w.handleKey(msg)
	}
	return nil
}

func (w *Watchtower) handleKey(msg tea.KeyPressMsg) Action {
	if w.detail {
		switch msg.String() {
		case "esc":
			w.closeDetail()
		case "q":
			return ActionClose{}
		case "up", "k":
			w.detailScroll = max(0, w.detailScroll-1)
		case "down", "j":
			w.detailScroll++
		case "pgup":
			w.detailScroll = max(0, w.detailScroll-w.detailPage())
		case "pgdown":
			w.detailScroll += w.detailPage()
		}
		return nil
	}
	switch msg.String() {
	case "esc", "q":
		return ActionClose{}
	case "up", "k":
		w.moveRow(-1)
	case "down", "j":
		w.moveRow(1)
	case "left", "h":
		w.moveCol(-1)
	case "right", "l":
		w.moveCol(1)
	case "enter":
		return w.openSelected()
	}
	return nil
}

// closeDetail leaves the read-only transcript and returns to the grid.
func (w *Watchtower) closeDetail() {
	w.detail = false
	w.detailRow = watchtower.Session{}
	w.detailScroll = 0
	w.clampSelection()
}

func (w *Watchtower) gridCols() int {
	avail := max(1, w.width-2)
	cols := max(1, (avail+watchtowerCardGap)/(watchtowerMinCardWidth+watchtowerCardGap))
	return min(cols, max(1, len(w.snap.Sessions)))
}

func (w *Watchtower) moveRow(delta int) {
	n := len(w.snap.Sessions)
	if n == 0 {
		return
	}
	cols := w.gridCols()
	row, col := w.selected/cols, w.selected%cols
	lastRow := (n - 1) / cols
	row = max(0, min(lastRow, row+delta))
	idx := min(n-1, row*cols+col)
	w.selected = idx
}

func (w *Watchtower) moveCol(delta int) {
	n := len(w.snap.Sessions)
	if n == 0 {
		return
	}
	cols := w.gridCols()
	row, col := w.selected/cols, w.selected%cols
	col = max(0, min(cols-1, col+delta))
	idx := row*cols + col
	if idx >= n {
		idx = n - 1
	}
	w.selected = idx
}

func (w *Watchtower) clampSelection() {
	if len(w.snap.Sessions) == 0 {
		w.selected = 0
		w.topRow = 0
		if !w.detail {
			w.detail = false
		}
		return
	}
	w.selected = max(0, min(len(w.snap.Sessions)-1, w.selected))
	if w.topRow > w.selected/w.gridCols() {
		w.topRow = w.selected / w.gridCols()
	}
}

// openSelected goes to the conversation when this machine owns it. A
// session on another machine has no local session to load, so enter opens
// its read-only transcript instead. Either way the agent is marked seen.
func (w *Watchtower) openSelected() Action {
	row, ok := w.selectedRow()
	if !ok {
		return nil
	}
	w.markSeen(row)
	if row.LocalSessionID == "" {
		w.detail = true
		w.detailRow = row
		w.detailScroll = 1 << 20 // Start at the newest transcript line.
		return nil
	}
	return ActionSelectSession{Session: session.Session{ID: row.LocalSessionID, Title: row.Title}}
}

// markSeen saves that the owner opened this agent and drops a finished
// card from the grid right away; the next refresh would drop it too.
func (w *Watchtower) markSeen(row watchtower.Session) {
	if w.svc != nil {
		w.svc.MarkSeen(row)
	}
	if row.Active() {
		return
	}
	filtered := w.snap.Sessions[:0]
	for _, s := range w.snap.Sessions {
		if s.ID != row.ID {
			filtered = append(filtered, s)
		}
	}
	w.snap.Sessions = filtered
	w.clampSelection()
}

func visibleSessions(rows []watchtower.Session) []watchtower.Session {
	out := make([]watchtower.Session, 0, len(rows))
	for _, row := range rows {
		if !row.Active() && row.Seen {
			continue
		}
		out = append(out, row)
	}
	return out
}

func (w *Watchtower) selectedRow() (watchtower.Session, bool) {
	if w.selected < 0 || w.selected >= len(w.snap.Sessions) {
		return watchtower.Session{}, false
	}
	return w.snap.Sessions[w.selected], true
}

// Draw implements [Dialog]. It fills the whole terminal and draws the
// Watchtower screen, not a centered dialog box.
func (w *Watchtower) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	w.width = area.Dx()
	w.height = area.Dy()
	if w.width <= 0 || w.height <= 0 {
		return nil
	}
	fill := lipgloss.NewStyle().
		Width(w.width).
		Height(w.height).
		Background(w.com.Styles.Background)
	uv.NewStyledString(fill.Render("")).Draw(scr, area)
	uv.NewStyledString(strings.Join(w.screenLines(), "\n")).Draw(scr, area)
	return nil
}

// screenLines lays out the whole screen: header, then the card grid or
// the read-only transcript or the empty state, then the help footer.
func (w *Watchtower) screenLines() []string {
	width, height := w.width, w.height
	if width <= 0 || height <= 0 {
		return nil
	}
	var lines []string
	if w.detail {
		lines = w.detailLines(width)
	} else {
		lines = w.gridLines(width, height)
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = fitWidth(line, width)
	}
	return out
}

// headerLine is the title, live summary and the auto-refresh indicator.
func (w *Watchtower) headerLine(width int, titleInfo string) string {
	t := w.com.Styles
	title := w.titleStyle().Render("Watchtower")
	if titleInfo != "" {
		title += "  " + titleInfo
	}
	live := lipgloss.NewStyle().Foreground(t.ANSI[2]).Render(styles.ToolPending) +
		w.dimStyle().Render(" live · updated "+ago(w.lastRefresh))
	return w.leftRight(title, live, width)
}

func (w *Watchtower) summaryText(width int) string {
	t := w.com.Styles
	counts := map[watchtower.State]int{}
	for _, row := range w.snap.Sessions {
		counts[row.State]++
	}
	sep := w.dimStyle().Render(" · ")
	var parts []string
	if n := counts[watchtower.StateRunning]; n > 0 {
		parts = append(parts, w.stateStyle(watchtower.StateRunning).Render(countText(n, "running")))
	}
	if n := counts[watchtower.StateWaiting]; n > 0 {
		parts = append(parts, w.stateStyle(watchtower.StateWaiting).Render(countText(n, "waiting on you")))
	}
	if n := counts[watchtower.StateStarting]; n > 0 {
		parts = append(parts, w.dimStyle().Render(countText(n, "starting")))
	}
	if n := counts[watchtower.StateDone]; n > 0 {
		parts = append(parts, w.stateStyle(watchtower.StateDone).Render(countText(n, "to read")))
	}
	if n := counts[watchtower.StateFailed]; n > 0 {
		parts = append(parts, w.stateStyle(watchtower.StateFailed).Render(countText(n, "failed")))
	}
	if n := counts[watchtower.StateStopped]; n > 0 {
		parts = append(parts, w.dimStyle().Render(countText(n, "stopped")))
	}
	if len(parts) == 0 {
		return ""
	}
	_ = t
	line := strings.Join(parts, sep)
	if lipgloss.Width(line) > max(0, width/2) {
		return ""
	}
	return line
}

func (w *Watchtower) ruleLine(width int) string {
	line := strings.Repeat("─", max(0, width-2))
	return w.dimStyle().Render(" " + ansi.Truncate(line, max(0, width-2), ""))
}

// gridLines builds the header, the reflowing card grid and the footer.
func (w *Watchtower) gridLines(width, height int) []string {
	var lines []string
	info := w.summaryText(width)
	lines = append(lines, w.headerLine(width, info))
	lines = append(lines, w.ruleLine(width))
	if w.err != "" && w.loaded {
		notice := w.stateStyle(watchtower.StateWaiting).Render("account records unavailable: ") +
			w.dimStyle().Render(ansi.Truncate(w.err, max(8, width-32), "…"))
		lines = append(lines, w.padLeft(notice, 1, width))
	}
	footer := renderDialogHelp(w.com.Styles, &w.help, w, width)
	headerH := len(lines)
	bodyH := max(1, height-headerH-1)
	body := w.gridBody(width, bodyH)
	lines = append(lines, body...)
	for len(lines) < height-1 {
		lines = append(lines, "")
	}
	if len(lines) > height-1 {
		lines = lines[:height-1]
	}
	lines = append(lines, footer)
	return lines
}

func (w *Watchtower) gridBody(width, bodyH int) []string {
	rows := w.snap.Sessions
	if len(rows) == 0 {
		return w.emptyBody(width, bodyH)
	}
	cols := w.gridCols()
	avail := max(1, width-2)
	cardW := max(watchtowerMinCardWidth, (avail-watchtowerCardGap*(cols-1))/cols)
	rowCount := (len(rows) + cols - 1) / cols
	visibleRows := max(1, (bodyH+watchtowerRowGap)/(watchtowerCardHeight+watchtowerRowGap))

	selRow := w.selected / cols
	if selRow < w.topRow {
		w.topRow = selRow
	}
	if selRow >= w.topRow+visibleRows {
		w.topRow = selRow - visibleRows + 1
	}
	w.topRow = max(0, min(w.topRow, max(0, rowCount-visibleRows)))

	body := make([]string, 0, bodyH)
	for r := w.topRow; r < rowCount && r < w.topRow+visibleRows; r++ {
		cards := make([]string, 0, min(cols, len(rows)-r*cols))
		for c := 0; c < cols && r*cols+c < len(rows); c++ {
			idx := r*cols + c
			cards = append(cards, w.renderCard(rows[idx], idx == w.selected, cardW))
		}
		rowsBlock := strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, cards...), "\n")
		for _, line := range rowsBlock {
			if len(body) >= bodyH {
				break
			}
			body = append(body, " "+line)
		}
		for g := 0; g < watchtowerRowGap && len(body) < bodyH && r+1 < rowCount && r+1 < w.topRow+visibleRows; g++ {
			body = append(body, "")
		}
	}
	return body
}

func (w *Watchtower) emptyBody(width, bodyH int) []string {
	msg := "Nothing is running right now."
	sub := "Agents that are running, waiting on you, or finished and not yet read will appear here."
	if !w.loaded {
		msg = "Reading your agents…"
		sub = "This screen updates by itself."
	} else if !w.snap.SignedIn {
		sub = "This machine only. Sign in to see cloud and other-machine agents too."
	}
	lines := []string{w.titleStyle().Render(msg)}
	for _, l := range wrapPlain(sub, max(20, min(72, width-8))) {
		lines = append(lines, w.dimStyle().Render(l))
	}
	top := max(1, (bodyH-len(lines))/2)
	body := make([]string, 0, bodyH)
	for i := 0; i < top && len(body) < bodyH; i++ {
		body = append(body, "")
	}
	for _, line := range lines {
		if len(body) >= bodyH {
			break
		}
		if lipgloss.Width(line) > width-4 {
			line = ansi.Truncate(line, max(8, width-4), "…")
		}
		pad := max(0, (width-lipgloss.Width(line))/2)
		body = append(body, strings.Repeat(" ", pad)+line)
	}
	return body
}

// renderCard draws one compact agent card. All cards have the same size
// so the grid stays organised at two agents and at thirty.
func (w *Watchtower) renderCard(row watchtower.Session, selected bool, cardW int) string {
	cw := max(8, cardW-4)
	style := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(w.stateColor(row.State)).
		Width(cardW)
	if selected {
		style = style.
			Border(lipgloss.DoubleBorder()).
			BorderForeground(w.com.Styles.Dialog.TitleGradFromColor)
	}
	content := []string{
		w.cardHead(row, cw),
		w.activeStyle(w.com.Styles).Bold(true).Render(ansi.Truncate(firstText(row.Title, "Untitled Session"), cw, "…")),
		w.dimStyle().Render(ansi.Truncate(w.projectLine(row), cw, "…")),
		w.dimStyle().Render(ansi.Truncate(w.placeLine(row), cw, "…")),
		w.cardActivity(row, cw),
		w.dimStyle().Render(ansi.Truncate(w.helpersLine(row), cw, "…")),
	}
	for i := range content {
		content[i] = fitWidth(content[i], cw)
	}
	return style.Render(strings.Join(content, "\n"))
}

func (w *Watchtower) cardHead(row watchtower.Session, cw int) string {
	label := stateLabel(row.State)
	glyph := w.stateGlyph(row.State)
	left := glyph + " " + w.stateStyle(row.State).Render(label)
	if !row.Active() && !row.Seen {
		left += " " + w.stateStyle(row.State).Render("unread")
	}
	age := w.ageText(row)
	return w.leftRight(left, w.dimStyle().Render(age), cw)
}

func stateLabel(state watchtower.State) string {
	switch state {
	case watchtower.StateRunning:
		return "RUNNING"
	case watchtower.StateWaiting:
		return "WAITING ON YOU"
	case watchtower.StateStarting:
		return "STARTING"
	case watchtower.StateDone:
		return "DONE"
	case watchtower.StateFailed:
		return "FAILED"
	case watchtower.StateStopped:
		return "STOPPED"
	}
	return strings.ToUpper(string(state))
}

// ageText says how long an active agent has been going, or when a
// finished one ended.
func (w *Watchtower) ageText(row watchtower.Session) string {
	now := time.Now()
	if row.Active() {
		start := row.StartedAt
		if start.IsZero() {
			start = row.LastActivity
		}
		if start.IsZero() {
			return ""
		}
		d := now.Sub(start)
		if d < 0 {
			d = 0
		}
		return duration(d)
	}
	ended := row.EndedAt
	if ended.IsZero() {
		ended = row.LastActivity
	}
	if ended.IsZero() {
		return ""
	}
	return "ended " + humanize.Time(ended)
}

func duration(d time.Duration) string {
	d = d.Truncate(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
}

func (w *Watchtower) projectLine(row watchtower.Session) string {
	if row.Project != "" {
		project := strings.TrimPrefix(row.Project, "https://")
		if i := strings.Index(project, "github.com/"); i >= 0 {
			return strings.TrimPrefix(project[i:], "github.com/")
		}
		return project
	}
	if row.ThreadID != "" {
		return "thread " + shortID(row.ThreadID)
	}
	return ""
}

func (w *Watchtower) placeLine(row watchtower.Session) string {
	place := row.Machine
	switch {
	case row.Source == "cloud":
		place = "cloud"
	case row.OnThisMachine() || row.Machine == w.snap.Machine:
		place = "this machine"
	case row.Machine != "":
		place = "machine " + row.Machine
	default:
		place = row.Source
	}
	parts := []string{}
	if place != "" {
		parts = append(parts, place)
	}
	if row.Model != "" {
		parts = append(parts, row.Model)
	}
	return strings.Join(parts, " · ")
}

// cardActivity shows what the agent is doing now, or the newest result
// line once it has finished.
func (w *Watchtower) cardActivity(row watchtower.Session, cw int) string {
	text := ""
	for _, event := range row.Recent {
		if event.Kind == "helper" {
			continue
		}
		if strings.TrimSpace(event.Text) != "" {
			text = event.Text
			break
		}
	}
	if text == "" {
		text = row.Prompt
	}
	if text == "" {
		if row.Active() {
			text = "waiting for its first prompt"
		} else {
			text = "no result on the account yet"
		}
	}
	prefix := "▸ "
	if !row.Active() {
		prefix = "→ "
	}
	glyph := w.stateStyle(row.State).Render(prefix)
	textStyle := w.activeStyle(w.com.Styles)
	if row.Active() {
		textStyle = w.dimStyle()
	}
	return glyph + textStyle.Render(ansi.Truncate(text, max(4, cw-2), "…"))
}

func (w *Watchtower) helpersLine(row watchtower.Session) string {
	if len(row.Helpers) == 0 {
		return ""
	}
	parts := make([]string, 0, watchtowerMaxHelpers+1)
	for i, helper := range row.Helpers {
		if i >= watchtowerMaxHelpers {
			parts = append(parts, fmt.Sprintf("+%d", len(row.Helpers)-i))
			break
		}
		name := firstText(helper.Name, "helper")
		parts = append(parts, name+" "+string(helper.State))
	}
	return "helpers: " + strings.Join(parts, " · ")
}

// detailLines draws the read-only transcript of an agent that lives on
// another machine or in the cloud.
func (w *Watchtower) detailLines(width int) []string {
	row := w.detailRow
	info := w.stateGlyph(row.State) + " " + w.stateStyle(row.State).Render(stateLabel(row.State))
	var lines []string
	lines = append(lines, w.headerLine(width, info))
	meta := w.placeLine(row) + " · read-only"
	lines = append(lines, w.dimStyle().Render(" "+ansi.Truncate(firstText(row.Title, "Untitled Session")+" · "+meta, max(8, width-2), "…")))
	lines = append(lines, w.ruleLine(width))

	footer := renderDialogHelp(w.com.Styles, &w.help, w, width)
	bodyH := max(1, w.height-len(lines)-1)
	transcript := w.transcriptLines(row, width-2)
	maxScroll := max(0, len(transcript)-bodyH)
	w.detailScroll = max(0, min(w.detailScroll, maxScroll))
	end := min(len(transcript), w.detailScroll+bodyH)
	if end > w.detailScroll {
		for _, line := range transcript[w.detailScroll:end] {
			lines = append(lines, " "+line)
		}
	}
	if len(transcript) == 0 {
		lines = append(lines, " "+w.dimStyle().Render("No transcript on the account yet."))
	}
	for len(lines) < w.height-1 {
		lines = append(lines, "")
	}
	lines = append(lines, footer)
	return lines
}

func (w *Watchtower) detailPage() int {
	return max(1, w.height-8)
}

func (w *Watchtower) transcriptLines(row watchtower.Session, width int) []string {
	if width <= 0 {
		return nil
	}
	events := make([]watchtower.Event, len(row.Recent))
	copy(events, row.Recent)
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	if len(events) > watchtowerTranscript {
		events = events[len(events)-watchtowerTranscript:]
	}
	var lines []string
	for _, event := range events {
		who := "agent"
		style := w.activeStyle(w.com.Styles)
		switch {
		case event.Role == "user":
			who = "you"
			style = w.titleStyle()
		case event.Role == "assistant" || event.Role == "":
			who = "agent"
		}
		if event.Kind == "helper" {
			who = "helper"
			style = w.dimStyle()
		}
		prefix := ""
		if !event.At.IsZero() {
			prefix = event.At.Format("15:04") + " "
		}
		label := w.dimStyle().Render(prefix + who + ": ")
		labelW := lipgloss.Width(label)
		wrapped := wrapPlain(strings.TrimSpace(event.Text), max(8, width-labelW))
		if len(wrapped) == 0 {
			continue
		}
		for i, part := range wrapped {
			if i == 0 {
				lines = append(lines, label+style.Render(part))
			} else {
				lines = append(lines, strings.Repeat(" ", labelW)+style.Render(part))
			}
		}
		lines = append(lines, "")
	}
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func (w *Watchtower) titleStyle() lipgloss.Style {
	return w.com.Styles.Dialog.TitleText.Bold(true)
}

func (w *Watchtower) activeStyle(t *styles.Styles) lipgloss.Style {
	return t.Dialog.NormalItem.Padding(0)
}

func (w *Watchtower) dimStyle() lipgloss.Style {
	return w.com.Styles.Dialog.SecondaryText.Padding(0)
}

func (w *Watchtower) stateColor(state watchtower.State) color.Color {
	t := w.com.Styles
	switch state {
	case watchtower.StateRunning:
		return t.ANSI[2]
	case watchtower.StateStarting:
		return t.Dialog.TitleGradFromColor
	case watchtower.StateWaiting:
		return t.ANSI[3]
	case watchtower.StateFailed:
		return t.Dialog.TitleError.GetForeground()
	case watchtower.StateDone:
		return t.Dialog.TitleGradFromColor
	case watchtower.StateStopped:
		return t.ANSI[8]
	}
	return t.ANSI[8]
}

func (w *Watchtower) stateStyle(state watchtower.State) lipgloss.Style {
	bold := state == watchtower.StateRunning || state == watchtower.StateWaiting || state == watchtower.StateFailed || state == watchtower.StateDone
	return w.activeStyle(w.com.Styles).Foreground(w.stateColor(state)).Bold(bold)
}

func (w *Watchtower) stateGlyph(state watchtower.State) string {
	glyphs := map[watchtower.State]string{
		watchtower.StateRunning:  watchtowerSpinnerFrames[w.tickFrame%len(watchtowerSpinnerFrames)],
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
		return []key.Binding{w.keyMap.Scroll, w.keyMap.Back, w.keyMap.Quit}
	}
	return []key.Binding{w.keyMap.Open, w.keyMap.Move, w.keyMap.Close, w.keyMap.Quit}
}

// FullHelp implements [help.KeyMap].
func (w *Watchtower) FullHelp() [][]key.Binding {
	return [][]key.Binding{w.ShortHelp()}
}

// leftRight puts one styled string at each edge of a fixed width line.
func (w *Watchtower) leftRight(left, right string, width int) string {
	lw, rw := lipgloss.Width(left), lipgloss.Width(right)
	if lw+rw+1 > width && rw < width {
		left = ansi.Truncate(left, max(0, width-rw-1), "…")
		lw = lipgloss.Width(left)
	}
	if rw >= width {
		right = ""
		rw = 0
	}
	gap := max(1, width-lw-rw)
	return left + strings.Repeat(" ", gap) + right
}

func (w *Watchtower) padLeft(text string, n, width int) string {
	if n <= 0 {
		return fitWidth(text, width)
	}
	return fitWidth(strings.Repeat(" ", n)+text, width)
}

// fitWidth truncates a styled line to width and pads it with spaces.
func fitWidth(line string, width int) string {
	if width <= 0 {
		return ""
	}
	line = ansi.Truncate(line, width, "")
	if pad := width - lipgloss.Width(line); pad > 0 {
		line += strings.Repeat(" ", pad)
	}
	return line
}

// wrapPlain word-wraps plain text to a column width.
func wrapPlain(text string, width int) []string {
	if width <= 0 {
		return nil
	}
	words := strings.Fields(text)
	if len(words) == 0 {
		return nil
	}
	var out []string
	line := ""
	for _, word := range words {
		for lipgloss.Width(word) > width {
			r := []rune(word)
			cut := len(r)
			for cut > 0 && lipgloss.Width(string(r[:cut])) > width {
				cut--
			}
			if cut == 0 {
				cut = 1
			}
			if line != "" {
				out = append(out, line)
				line = ""
			}
			out = append(out, string(r[:cut]))
			word = string(r[cut:])
		}
		if line == "" {
			line = word
		} else if lipgloss.Width(line)+1+lipgloss.Width(word) <= width {
			line += " " + word
		} else {
			out = append(out, line)
			line = word
		}
	}
	if line != "" {
		out = append(out, line)
	}
	return out
}

func countText(n int, label string) string {
	return fmt.Sprintf("%d %s", n, label)
}

func firstText(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// ago renders how long ago an event happened, in the same words the
// session list uses.
func ago(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	if time.Since(t) < time.Second {
		return "just now"
	}
	return humanize.Time(t)
}
