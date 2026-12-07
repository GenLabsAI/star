package dialog

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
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

// ReviewID is the identifier for the review dialog.
const ReviewID = "review"

const (
	// reviewVisibleRows caps the finding list so a long review scrolls
	// instead of growing past the screen.
	reviewVisibleRows = 14
	// reviewExcerptContext is how many lines surround a finding in the
	// owned excerpt view.
	reviewExcerptContext = 4
	// reviewDialogMaxWidth is wider than the default dialog: a finding
	// row carries a severity tag, file:line and a message, and 70 columns
	// truncates the message to uselessness.
	reviewDialogMaxWidth = 100
	// reviewMinMessageWidth is the narrowest message column worth keeping
	// beside a file:line. Below it the message moves to its own lines
	// under the tag column instead of being squeezed into a sliver.
	reviewMinMessageWidth = 20
)

// reviewLocationShareNum/Den bound how much of a finding row the file:line
// may take before it is shortened: two fifths. A deep path then loses its
// leading directories rather than the message losing its room.
const (
	reviewLocationShareNum = 2
	reviewLocationShareDen = 5
)

// Review shows the findings of one completed review, and how they differ
// from the previous run of the same target. Enter jumps to the finding's
// line, t hands it to the main agent as a task, r reruns the review.
type Review struct {
	com    *common.Common
	result review.Result
	cmp    review.Comparison
	dir    string

	rows   []reviewRow
	cursor int
	offset int

	detail       bool
	excerpt      []string
	excerptLine  int
	detailOffset int

	status string

	width  int
	help   help.Model
	keyMap struct {
		Up    key.Binding
		Down  key.Binding
		Jump  key.Binding
		Task  key.Binding
		Rerun key.Binding
		Back  key.Binding
		Close key.Binding
	}
}

// reviewRow is either a section header or a finding.
type reviewRow struct {
	section string
	finding *review.Finding
}

var _ Dialog = (*Review)(nil)

// NewReview creates the dialog for a completed review, compared against the
// previous review of the same mode and target (cmp.Previous is nil on a
// first run). dir is the working tree, used to read a finding's excerpt when
// no external editor is configured.
func NewReview(com *common.Common, result review.Result, cmp review.Comparison, dir string) *Review {
	r := &Review{com: com, result: result, cmp: cmp, dir: dir}
	r.help = help.New()
	r.help.Styles = com.Styles.DialogHelpStyles()

	r.keyMap.Up = key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up"))
	r.keyMap.Down = key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down"))
	r.keyMap.Jump = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "jump"))
	r.keyMap.Task = key.NewBinding(key.WithKeys("t"), key.WithHelp("t", "hand to agent"))
	r.keyMap.Rerun = key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "re-review"))
	r.keyMap.Back = key.NewBinding(key.WithKeys("esc", "backspace"), key.WithHelp("esc", "back"))
	r.keyMap.Close = CloseKey

	r.rows = r.buildRows()
	r.cursor = r.firstFinding()
	return r
}

// ID implements Dialog.
func (r *Review) ID() string { return ReviewID }

// Findings returns the findings on screen, for tests.
func (r *Review) Findings() []review.Finding { return r.result.Findings }

// Selected returns the finding under the cursor, or false when there is
// none.
func (r *Review) Selected() (review.Finding, bool) {
	if r.cursor < 0 || r.cursor >= len(r.rows) || r.rows[r.cursor].finding == nil {
		return review.Finding{}, false
	}
	return *r.rows[r.cursor].finding, true
}

// buildRows flattens the comparison into sections. A first run has one
// unnamed section; a rerun orders new, remaining, then resolved so the
// actionable findings come first.
func (r *Review) buildRows() []reviewRow {
	var rows []reviewRow
	add := func(section string, findings []review.Finding) {
		if len(findings) == 0 {
			return
		}
		rows = append(rows, reviewRow{section: section})
		for i := range findings {
			rows = append(rows, reviewRow{finding: &findings[i]})
		}
	}
	if r.cmp.Previous == nil {
		add("", r.result.Findings)
		return rows
	}
	add("NEW", r.cmp.New)
	add("STILL OPEN", r.cmp.Remaining)
	add("RESOLVED", r.cmp.Resolved)
	return rows
}

// firstFinding returns the index of the first finding row, or -1.
func (r *Review) firstFinding() int {
	for i, row := range r.rows {
		if row.finding != nil {
			return i
		}
	}
	return -1
}

// move advances the cursor to the next finding row in direction step.
func (r *Review) move(step int) {
	for i := r.cursor + step; i >= 0 && i < len(r.rows); i += step {
		if r.rows[i].finding != nil {
			r.cursor = i
			r.offset = reviewOffset(r.cursor, r.offset, len(r.rows))
			return
		}
	}
}

// HandleMsg implements Dialog.
func (r *Review) HandleMsg(msg tea.Msg) Action {
	press, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}

	if r.detail {
		switch {
		case key.Matches(press, r.keyMap.Up):
			r.detailOffset = max(0, r.detailOffset-1)
		case key.Matches(press, r.keyMap.Down):
			r.detailOffset = min(max(0, len(r.excerpt)-reviewVisibleRows), r.detailOffset+1)
		case key.Matches(press, r.keyMap.Back):
			r.detail = false
			r.detailOffset = 0
		case key.Matches(press, r.keyMap.Close):
			return ActionClose{}
		}
		return nil
	}

	switch {
	case key.Matches(press, r.keyMap.Up):
		r.move(-1)
	case key.Matches(press, r.keyMap.Down):
		r.move(1)
	case key.Matches(press, r.keyMap.Jump):
		finding, ok := r.Selected()
		if !ok {
			return nil
		}
		if finding.Line > 0 && reviewEditorConfigured() {
			return ActionReviewJump{File: finding.File, Line: finding.Line}
		}
		if err := r.showExcerpt(finding); err != nil {
			r.status = err.Error()
		}
	case key.Matches(press, r.keyMap.Task):
		finding, ok := r.Selected()
		if !ok {
			return nil
		}
		return ActionReviewTask{Finding: finding}
	case key.Matches(press, r.keyMap.Rerun):
		return ActionReviewRerun{Mode: r.result.Mode, Target: r.result.Target}
	case key.Matches(press, r.keyMap.Close):
		return ActionClose{}
	}
	return nil
}

// showExcerpt loads the code around a finding for the in-dialog view used
// when there is no external editor to jump into.
func (r *Review) showExcerpt(finding review.Finding) error {
	lines, target, err := ReadExcerpt(r.dir, finding.File, finding.Line, reviewExcerptContext)
	if err != nil {
		return fmt.Errorf("cannot show %s: %w", finding.File, err)
	}
	r.excerpt = lines
	r.excerptLine = target
	r.detailOffset = max(0, target-reviewExcerptContext)
	r.detail = true
	return nil
}

// reviewEditorConfigured reports whether $EDITOR or $VISUAL is set, meaning
// Enter can hand the line to a real editor.
func reviewEditorConfigured() bool {
	return strings.TrimSpace(os.Getenv("EDITOR")) != "" || strings.TrimSpace(os.Getenv("VISUAL")) != ""
}

// ReadExcerpt returns numbered lines around line from dir/file. The second
// return value is the target line's index in the slice, so the caller can
// highlight it. A line of zero shows the top of the file.
func ReadExcerpt(dir, file string, line, context int) ([]string, int, error) {
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(file)))
	if err != nil {
		return nil, 0, err
	}
	all := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if line <= 0 {
		line = 1
	}
	context = max(1, context)
	start := max(1, line-context)
	end := min(len(all), line+context)
	lines := make([]string, 0, end-start+1)
	for n := start; n <= end; n++ {
		lines = append(lines, fmt.Sprintf("%4d| %s", n, all[n-1]))
	}
	return lines, line - start, nil
}

// Draw implements Dialog.
func (r *Review) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	t := r.com.Styles
	// Clamp to the drawable area: a floor above area.Dx() spills the frame
	// off a small terminal instead of shrinking the text.
	r.width = max(0, min(reviewDialogMaxWidth, area.Dx()-t.Dialog.View.GetHorizontalFrameSize()))
	DrawCenter(scr, area, r.dialogContent())
	return nil
}

func (r *Review) dialogContent() string {
	t := r.com.Styles
	innerWidth := r.width - t.Dialog.View.GetHorizontalFrameSize()
	rc := NewRenderContext(t, r.width)
	rc.Title = r.result.Mode.Title()
	rc.TitleInfo = t.Dialog.SecondaryText.Render(r.result.Target.Label())
	rc.AddPart(r.summary(innerWidth))
	rc.AddPart(r.innerContent(innerWidth))
	if r.status != "" {
		rc.AddPart(t.Dialog.SecondaryText.Width(innerWidth).Padding(0, 1).Render(r.status))
	}
	rc.Help = renderDialogHelp(t, &r.help, r, innerWidth)
	return rc.Render()
}

// summary is the diff line: what changed since the last review, and how
// much was read.
func (r *Review) summary(innerWidth int) string {
	t := r.com.Styles
	var parts []string
	if r.cmp.Previous != nil {
		parts = append(parts, r.cmp.Summary())
	} else if len(r.result.Findings) == 0 {
		parts = append(parts, "No findings")
	} else {
		parts = append(parts, r.result.Summary())
	}
	meta := fmt.Sprintf("%d file(s), %.1f KB read", len(r.result.Files), float64(r.result.Bytes)/1024)
	if r.result.Dropped > 0 {
		meta += fmt.Sprintf(", %d dropped", r.result.Dropped)
	}
	parts = append(parts, meta)
	return t.Dialog.SecondaryText.Width(innerWidth).Padding(0, 1).Render(strings.Join(parts, " · "))
}

func (r *Review) innerContent(innerWidth int) string {
	t := r.com.Styles
	if r.detail {
		return r.excerptView(innerWidth)
	}
	if len(r.rows) == 0 {
		return t.Dialog.SecondaryText.Width(innerWidth).Padding(0, 1).
			Render("Nothing to report. Re-run with r after changing code.")
	}

	visible := min(reviewVisibleRows, len(r.rows))
	first := reviewOffset(r.cursor, r.offset, len(r.rows))
	last := min(len(r.rows), first+visible)
	lines := make([]string, 0, visible)
	for i := first; i < last; i++ {
		row := r.rows[i]
		if row.finding == nil {
			lines = append(lines, t.Dialog.SecondaryText.Padding(0, 1).Render(row.section))
			continue
		}
		lines = append(lines, r.renderFinding(*row.finding, i == r.cursor, innerWidth))
	}
	return strings.Join(lines, "\n")
}

// renderFinding draws one finding as a word-wrapped block. The severity tag
// and file:line stay on the first line and the message hangs from the tag
// column, so a continuation line never falls back to the dialog border.
//
// Every line is built to the content area minus the row style's own padding.
// Truncating to the content width and then wrapping the row in a padded style
// makes the row wider than the box, and lipgloss re-wraps its tail mid-word
// onto an unindented second line - the review dialog's wrapping glitch.
func (r *Review) renderFinding(f review.Finding, selected bool, width int) string {
	t := r.com.Styles
	base := t.Dialog.NormalItem
	marker := "  "
	if selected {
		marker = "› "
		base = t.Dialog.SelectedItem
	}

	tag := severityTag(f.Severity)
	// The tag keeps its severity colour and picks up the row's selection
	// background, without inheriting the row's padding.
	tagStyle := r.severityStyle(f.Severity).Inherit(base)
	body := base.Padding(0)

	padLeft, padRight := base.GetPaddingLeft(), base.GetPaddingRight()
	textWidth := max(1, width-padLeft-padRight)

	gutter := lipgloss.Width(marker) + lipgloss.Width(tag) + 1
	locBudget := max(0, textWidth*reviewLocationShareNum/reviewLocationShareDen-gutter)
	loc := shortenLocation(f.String(), locBudget)
	locWidth := lipgloss.Width(loc)

	const gap = "  "
	msgWidth := textWidth - gutter - locWidth - lipgloss.Width(gap)
	first := strings.Repeat(" ", padLeft) + marker + tag + " " + loc
	var rest []string
	hanging := 0
	if msgWidth >= reviewMinMessageWidth || msgWidth >= textWidth-gutter {
		if wrapped := wrapReviewText(f.Message, msgWidth); len(wrapped) > 0 {
			first += gap + wrapped[0]
			rest = wrapped[1:]
		}
		hanging = gutter + locWidth + lipgloss.Width(gap)
	} else {
		// A long path leaves too little room beside it; put the whole
		// message under the tag column rather than in a sliver, and drop
		// to the margin on a terminal too narrow for that indent.
		hanging = gutter
		if textWidth-gutter < reviewMinMessageWidth {
			hanging = 0
		}
		rest = wrapReviewText(f.Message, textWidth-hanging)
	}
	lines := append([]string{first}, indentReviewLines(rest, padLeft+hanging)...)

	// Fill each line to the dialog's content width so the row background is
	// a solid bar, then render padding-free so the tag splice adds no cells.
	tagAt := padLeft + len(marker)
	var b strings.Builder
	for i, line := range lines {
		line += strings.Repeat(" ", max(0, width-lipgloss.Width(line)))
		if i == 0 {
			b.WriteString(body.Render(line[:tagAt]))
			b.WriteString(tagStyle.Render(tag))
			b.WriteString(body.Render(line[tagAt+len(tag):]))
		} else {
			b.WriteString(body.Render(line))
		}
		if i < len(lines)-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// wrapReviewText word-wraps text to width. A word longer than the width is
// broken rather than allowed to overflow, so a path or URL cannot spill past
// the dialog border.
func wrapReviewText(text string, width int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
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

func (r *Review) severityStyle(severity review.Severity) lipgloss.Style {
	t := r.com.Styles
	switch severity {
	case review.SeverityError:
		return t.LSP.ErrorDiagnostic.Bold(true)
	case review.SeverityWarning:
		return t.LSP.WarningDiagnostic.Bold(true)
	default:
		return t.LSP.InfoDiagnostic.Bold(true)
	}
}

// excerptView renders the code around the selected finding with its line
// marked.
func (r *Review) excerptView(innerWidth int) string {
	t := r.com.Styles
	visible := min(reviewVisibleRows, len(r.excerpt))
	start := max(0, min(r.detailOffset, len(r.excerpt)-visible))
	end := min(len(r.excerpt), start+visible)
	lines := make([]string, 0, visible)
	for i := start; i < end; i++ {
		style := t.Dialog.NormalItem
		if i == r.excerptLine {
			style = t.Dialog.SelectedItem
		}
		// The row style pads inside the content area, so the text is
		// truncated to what is left of it; truncating to innerWidth and
		// then padding pushes the tail past the border.
		lineWidth := max(1, innerWidth-style.GetHorizontalFrameSize())
		lines = append(lines, style.Render(ansi.Truncate(r.excerpt[i], lineWidth, "…")))
	}
	return strings.Join(lines, "\n")
}

// ShortHelp implements [help.KeyMap].
func (r *Review) ShortHelp() []key.Binding {
	if r.detail {
		return []key.Binding{r.keyMap.Up, r.keyMap.Down, r.keyMap.Back, r.keyMap.Close}
	}
	return []key.Binding{r.keyMap.Up, r.keyMap.Down, r.keyMap.Jump, r.keyMap.Task, r.keyMap.Rerun, r.keyMap.Close}
}

// FullHelp implements [help.KeyMap].
func (r *Review) FullHelp() [][]key.Binding {
	return [][]key.Binding{r.ShortHelp()}
}

// severityTag is the fixed-width label at the start of a finding row.
func severityTag(severity review.Severity) string {
	switch severity {
	case review.SeverityError:
		return "ERROR"
	case review.SeverityWarning:
		return "WARN "
	default:
		return "NOTE "
	}
}

// reviewOffset keeps the cursor inside the visible window.
func reviewOffset(cursor, offset, total int) int {
	visible := min(reviewVisibleRows, total)
	if cursor < offset {
		return cursor
	}
	if cursor >= offset+visible {
		return cursor - visible + 1
	}
	return max(0, min(offset, max(0, total-visible)))
}
