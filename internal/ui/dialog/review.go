package dialog

import (
	"fmt"
	"os"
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
	r.width = max(30, min(reviewDialogMaxWidth, area.Dx()-t.Dialog.View.GetHorizontalFrameSize()))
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

// renderFinding colours the severity tag and keeps file:line and the message
// on one row, so a long list stays scannable.
func (r *Review) renderFinding(f review.Finding, selected bool, width int) string {
	t := r.com.Styles
	tag := severityTag(f.Severity)
	prefix := "  "
	base := t.Dialog.NormalItem
	if selected {
		prefix = "› "
		base = t.Dialog.SelectedItem
	}
	plain := prefix + tag + " " + f.String() + "  " + f.Message
	plain = ansi.Truncate(plain, width, "…")

	// Recolour only the tag: wrapping the whole row in the severity colour
	// would lose the selection background.
	idx := strings.Index(plain, tag)
	if idx < 0 {
		return base.Render(plain)
	}
	return base.Render(plain[:idx]) +
		r.severityStyle(f.Severity).Render(tag) +
		base.Render(plain[idx+len(tag):])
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
		lines = append(lines, style.Render(ansi.Truncate(r.excerpt[i], innerWidth, "…")))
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
