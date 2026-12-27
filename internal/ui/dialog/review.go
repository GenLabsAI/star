package dialog

import (
	"fmt"
	"path"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/review"
	"github.com/charmbracelet/crush/internal/ui/common"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// ReviewID is the identifier for the live review pane.
const ReviewID = "review"

const (
	reviewMaxWidth  = 96
	reviewMaxHeight = 22
	// reviewMinMessageWidth is the narrowest title column worth keeping
	// beside a file:line. Below it the title moves to its own lines under
	// the row gutter instead of being squeezed into a sliver.
	reviewMinMessageWidth = 20
	// reviewLocationShareNum/Den bound how much of a finding row the
	// file:line may take before it is shortened: two fifths.
	reviewLocationShareNum = 2
	reviewLocationShareDen = 5
)

// Review is the live review pane. Findings arrive while the agent works;
// once the agent sends its done signal the rows become a multi-select list
// with Fix Selected and Fix All.
type Review struct {
	com      *common.Common
	kind     review.Kind
	findings []review.Finding
	selected map[string]bool

	cursor int
	offset int
	// visible is how many finding rows fit, learnt at draw time so key
	// handling can scroll without measuring twice.
	visible int

	running  bool
	finished bool
	errMsg   string

	help   help.Model
	keyMap struct {
		Up, Down, Toggle, FixSelected, FixAll, Close key.Binding
	}
}

var (
	_ Dialog = (*Review)(nil)
	// Review answers help.KeyMap; the pane footer is rendered from it.
	_ help.KeyMap = (*Review)(nil)
)

// NewReview creates an empty pane in the running state.
func NewReview(com *common.Common, kind review.Kind) *Review {
	r := &Review{
		com:      com,
		kind:     kind,
		selected: make(map[string]bool),
		running:  true,
	}
	h := help.New()
	h.Styles = com.Styles.DialogHelpStyles()
	r.help = h

	r.keyMap.Up = key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up"))
	r.keyMap.Down = key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down"))
	r.keyMap.Toggle = key.NewBinding(key.WithKeys(" ", "space"), key.WithHelp("space", "toggle"))
	r.keyMap.FixSelected = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "fix selected"))
	r.keyMap.FixAll = key.NewBinding(key.WithKeys("A", "shift+a"), key.WithHelp("A", "fix all"))
	r.keyMap.Close = escKey("close")
	return r
}

// ID implements Dialog.
func (r *Review) ID() string { return ReviewID }

// Running reports whether the agent is still reviewing.
func (r *Review) Running() bool { return r.running }

// Finished reports whether the agent sent its done signal.
func (r *Review) Finished() bool { return r.finished }

// Findings returns every finding seen so far, in arrival order.
func (r *Review) Findings() []review.Finding {
	return append([]review.Finding(nil), r.findings...)
}

// Selected returns the findings the user checked, in arrival order.
func (r *Review) Selected() []review.Finding {
	out := make([]review.Finding, 0, len(r.findings))
	for _, f := range r.findings {
		if r.selected[f.ID] {
			out = append(out, f)
		}
	}
	return out
}

// AddText parses complete REVIEW_FINDING lines and adds the new ones. It
// returns the findings that were added, so the caller can repaint or
// report the live count.
func (r *Review) AddText(text string) []review.Finding {
	var added []review.Finding
	for _, f := range review.ParseFindings(text) {
		if r.add(f) {
			added = append(added, f)
		}
	}
	return added
}

// AddFinding adds one finding unless its stable ID is already present.
func (r *Review) AddFinding(f review.Finding) bool { return r.add(f) }

func (r *Review) add(f review.Finding) bool {
	if f.ID == "" {
		return false
	}
	// A model rewords the same defect between runs. Treat a fuzzy match as
	// the same finding so a reworded row is not added beside the original.
	for _, existing := range r.findings {
		if existing.ID == f.ID || review.SameDefect(existing, f) {
			return false
		}
	}
	r.findings = append(r.findings, f)
	return true
}

// SetDone stops the run and turns the rows into a multi-select list.
func (r *Review) SetDone() {
	r.running = false
	r.finished = true
	r.errMsg = ""
	if r.cursor >= len(r.findings) {
		r.cursor = max(0, len(r.findings)-1)
	}
}

// SetError ends the pane with a visible reason instead of pretending the
// change is clean.
func (r *Review) SetError(msg string) {
	r.running = false
	r.finished = false
	r.errMsg = strings.TrimSpace(msg)
}

// HandleMsg implements [Dialog].
func (r *Review) HandleMsg(msg tea.Msg) Action {
	keyMsg, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}
	switch {
	case key.Matches(keyMsg, r.keyMap.Close):
		return ActionReviewCancel{}
	case key.Matches(keyMsg, r.keyMap.Up):
		r.move(-1)
	case key.Matches(keyMsg, r.keyMap.Down):
		r.move(1)
	case !r.finished:
		return nil
	case key.Matches(keyMsg, r.keyMap.Toggle):
		if f, ok := r.current(); ok {
			r.selected[f.ID] = !r.selected[f.ID]
			if !r.selected[f.ID] {
				delete(r.selected, f.ID)
			}
		}
	case key.Matches(keyMsg, r.keyMap.FixSelected):
		return ActionReviewFix{Findings: r.Selected()}
	case key.Matches(keyMsg, r.keyMap.FixAll):
		return ActionReviewFix{Findings: r.Findings(), All: true}
	}
	return nil
}

func (r *Review) current() (review.Finding, bool) {
	if r.cursor < 0 || r.cursor >= len(r.findings) {
		return review.Finding{}, false
	}
	return r.findings[r.cursor], true
}

func (r *Review) move(delta int) {
	n := len(r.findings)
	if n == 0 {
		return
	}
	r.cursor = (r.cursor + delta + n) % n
	if r.visible > 0 {
		if r.cursor < r.offset {
			r.offset = r.cursor
		}
		if r.cursor >= r.offset+r.visible {
			r.offset = r.cursor - r.visible + 1
		}
	}
}

// dialogWidth returns the total dialog width and its inner content width
// clamped to the drawable area, so a small terminal shrinks the pane instead
// of spilling the frame past the edge.
func (r *Review) dialogWidth(areaWidth int) (total, inner int) {
	frame := r.com.Styles.Dialog.View.GetHorizontalFrameSize()
	total = max(0, min(reviewMaxWidth, areaWidth-frame))
	return total, max(1, total-frame)
}

// Draw implements [Dialog].
func (r *Review) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	total, inner := r.dialogWidth(area.Dx())
	maxHeight := max(6, area.Dy()-2)
	DrawCenter(scr, area, r.renderDialog(total, inner, maxHeight), r.com.Styles.Background)
	return nil
}

// renderDialog builds the pane at the given total and inner widths.
func (r *Review) renderDialog(width, inner, maxHeight int) string {
	t := r.com.Styles
	rc := NewRenderContext(t, width)
	rc.Title = r.kind.Title()
	if info := r.titleInfo(); info != "" {
		rc.TitleInfo = t.Dialog.SecondaryText.Render(info)
	}

	if r.errMsg != "" {
		rc.AddPart(t.Dialog.SecondaryText.Render("The review stopped: " + r.errMsg))
		rc.Help = renderDialogHelp(t, &r.help, r, inner)
		return rc.Render()
	}

	if r.running {
		rc.AddPart(t.Dialog.PrimaryText.Render("Reviewing code..."))
	}

	if len(r.findings) == 0 && r.finished {
		rc.AddPart(t.Dialog.SecondaryText.Render("No findings. The change looks clean against this review's focus."))
		rc.Help = renderDialogHelp(t, &r.help, r, inner)
		return rc.Render()
	}

	// The list scrolls inside a fixed box so a long review does not push
	// the footer off the screen.
	chrome := 8 // title, running line, still-reviewing line, buttons, help
	rowsHeight := min(maxHeight-chrome, max(3, maxHeight-2))
	r.visible = max(1, rowsHeight)
	end := min(len(r.findings), r.offset+rowsHeight)
	var rows []string
	for i := r.offset; i < end; i++ {
		rows = append(rows, r.findingRow(i, inner))
	}
	if len(rows) > 0 {
		rc.AddPart(strings.Join(rows, "\n"))
	}

	if r.running {
		rc.AddPart(t.Dialog.SecondaryText.Render("Still reviewing..."))
	}

	if r.finished {
		rc.AddPart(t.Dialog.SecondaryText.Render("Review complete. Select findings to fix."))
		rc.AddPart(r.buttons(inner))
	}

	rc.Help = renderDialogHelp(t, &r.help, r, inner)
	return rc.Render()
}

func (r *Review) titleInfo() string {
	if r.errMsg != "" {
		return "stopped"
	}
	if r.running {
		if n := len(r.findings); n > 0 {
			return fmt.Sprintf("%d so far", n)
		}
		return ""
	}
	return review.Summary(r.findings)
}

// findingRow renders one selectable finding: its checkbox, severity, title
// and location. The title wraps at word boundaries and continuation lines
// hang from the row gutter. Every line is sized to the inner content width
// minus the row style's own padding, then rendered padding-free so the row
// never spills past the dialog border or loses its selection background.
func (r *Review) findingRow(i, width int) string {
	t := r.com.Styles
	f := r.findings[i]
	active := i == r.cursor && !r.running

	style := t.Dialog.NormalItem
	if active {
		style = t.Dialog.SelectedItem
	}
	body := style.Padding(0)
	padLeft, padRight := style.GetPaddingLeft(), style.GetPaddingRight()
	textWidth := max(1, width-padLeft-padRight)

	cursor := "  "
	if active {
		cursor = "❯ "
	}
	check := "[ ] "
	if r.selected[f.ID] {
		check = "[x] "
	}
	sev := fmt.Sprintf("%s %-5s", severityMark(f.Severity), strings.ToUpper(string(f.Severity)))
	prefix := strings.Repeat(" ", padLeft) + cursor + check + sev + " "
	gutter := lipgloss.Width(prefix)

	loc := f.Location()
	if loc == "" {
		loc = "no location"
	}
	locBudget := max(0, textWidth*reviewLocationShareNum/reviewLocationShareDen-gutter)
	loc = shortenLocation(loc, locBudget)
	locWidth := lipgloss.Width(loc)

	const gap = "  "
	var lines []string
	firstAvail := textWidth - gutter - locWidth - lipgloss.Width(gap)
	if firstAvail >= reviewMinMessageWidth || firstAvail >= textWidth-gutter {
		wrapped := wrapReviewText(f.Title, max(1, firstAvail))
		first := prefix
		if len(wrapped) > 0 {
			first += wrapped[0]
		}
		pad := max(lipgloss.Width(gap), textWidth-lipgloss.Width(first)-locWidth)
		lines = append(lines, first+strings.Repeat(" ", pad)+loc)
		if len(wrapped) > 1 {
			lines = append(lines, indentReviewLines(wrapped[1:], padLeft+gutter)...)
		}
	} else {
		// A long path leaves too little room beside it; put the whole
		// title under the row gutter rather than in a sliver, and drop to
		// the margin on a terminal too narrow for that indent.
		lines = append(lines, prefix+loc)
		hanging := gutter
		if textWidth-gutter < reviewMinMessageWidth {
			hanging = 0
		}
		rest := wrapReviewText(f.Title, max(1, textWidth-hanging))
		lines = append(lines, indentReviewLines(rest, padLeft+hanging)...)
	}

	for j := range lines {
		lines[j] += strings.Repeat(" ", max(0, width-lipgloss.Width(lines[j])))
	}
	var b strings.Builder
	for j, line := range lines {
		if j > 0 {
			b.WriteString("\n")
		}
		b.WriteString(body.Render(line))
	}
	return b.String()
}

// wrapReviewText splits text into word-wrapped lines at width. Empty text
// yields no lines.
func wrapReviewText(text string, width int) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return strings.Split(ansi.Wrap(text, max(1, width), ""), "\n")
}

// indentReviewLines prefixes every line with pad spaces.
func indentReviewLines(lines []string, pad int) []string {
	pad = max(0, pad)
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, strings.Repeat(" ", pad)+line)
	}
	return out
}

// shortenLocation trims a file:line to width, keeping the file name and line
// number: a deep path loses its leading directories instead of its identity.
// A location that already fits is returned unchanged.
func shortenLocation(loc string, width int) string {
	if lipgloss.Width(loc) <= width {
		return loc
	}
	if width <= 0 {
		return "…"
	}
	if base := path.Base(loc); width > 1 && lipgloss.Width(base)+2 <= width {
		return "…/" + base
	}
	return ansi.TruncateLeft(loc, lipgloss.Width(loc)-width+1, "…")
}

// buttons renders the two actions as visible buttons. Fix Selected is
// dimmed while nothing is checked.
func (r *Review) buttons(width int) string {
	t := r.com.Styles
	selected := len(r.Selected())
	fixSelected := t.Button.Inactive
	if selected > 0 {
		fixSelected = t.Button.Focused
	}
	line := fixSelected.Render(fmt.Sprintf(" Fix Selected (%d) ", selected)) +
		"  " + t.Button.Blurred.Render(" Fix All ")
	return lipgloss.NewStyle().Width(width).Render(ansi.Truncate(line, width, "…"))
}

// severityMark is a one-cell cue for a finding's severity.
func severityMark(s review.Severity) string {
	switch s {
	case review.Blocker:
		return "■"
	case review.Major:
		return "▲"
	case review.Minor:
		return "●"
	default:
		return "·"
	}
}

// ShortHelp implements [help.KeyMap].
func (r *Review) ShortHelp() []key.Binding {
	if r.errMsg != "" {
		return []key.Binding{r.keyMap.Close}
	}
	if r.running {
		return []key.Binding{r.keyMap.Close}
	}
	return []key.Binding{r.keyMap.Up, r.keyMap.Toggle, r.keyMap.FixSelected, r.keyMap.FixAll, r.keyMap.Close}
}

// FullHelp implements [help.KeyMap].
func (r *Review) FullHelp() [][]key.Binding {
	return [][]key.Binding{r.ShortHelp()}
}
