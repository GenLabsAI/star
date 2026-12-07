package dialog

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/review"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/x/ansi"
)

// longReview returns a review whose findings are long enough to wrap, plus a
// file path long enough to squeeze the message column. It has a previous run,
// so it also exercises the NEW / STILL OPEN / RESOLVED sections.
func longReview() *Review {
	previous := []review.Finding{
		{File: "store.go", Line: 22, Severity: review.SeverityError, Message: "unchecked error"},
		{File: "store.go", Line: 12, Severity: review.SeverityNote, Message: "Unused import log"},
	}
	current := review.Result{
		Mode:   review.ModeReview,
		Target: review.Uncommitted(),
		Files:  []string{"handler.go", "store.go"},
		Bytes:  2048,
		Findings: []review.Finding{
			{
				File:     "handler.go",
				Line:     14,
				Severity: review.SeverityError,
				Message:  "Path traversal vulnerability allows reading files outside /srv/files using unvalidated query input from the request",
			},
			{
				File:     "internal/agent/tools/very/deeply/nested/package/implementation_file_with_a_long_name.go",
				Line:     912,
				Severity: review.SeverityWarning,
				Message:  "Concurrency bug: the mutex is declared but never locked when accessing shared state",
			},
			{
				File:     "store.go",
				Line:     44,
				Severity: review.SeverityNote,
				Message:  "Sensitivity leak: Get logs the API key to the log, risking exposure of credentials in shared log storage",
			},
			{
				File:     "store.go",
				Line:     12,
				Severity: review.SeverityNote,
				Message:  "Unused import log",
			},
		},
	}
	cmp := review.Compare(previous, current.Findings)
	cmp.Previous = &review.Result{Mode: review.ModeReview, Target: review.Uncommitted(), Findings: previous}

	return NewReview(common.NewCommon(nil, ""), current, cmp, ".")
}

// containsRun reports whether want appears in got as a contiguous run.
func containsRun(got, want []string) bool {
	if len(want) == 0 {
		return true
	}
	for i := 0; i+len(want) <= len(got); i++ {
		match := true
		for j := range want {
			if got[i+j] != want[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// findingLines returns the rendered lines of the findings in a dialog body,
// split into one slice per finding. A finding starts on a line carrying a
// severity tag; every following line that does not carry one is a wrapped
// continuation of it.
func findingLines(body string) [][]string {
	var findings [][]string
	for _, line := range strings.Split(body, "\n") {
		plain := ansi.Strip(line)
		if strings.Contains(plain, "ERROR ") || strings.Contains(plain, "WARN  ") || strings.Contains(plain, "NOTE  ") {
			findings = append(findings, []string{plain})
			continue
		}
		if len(findings) > 0 && len(strings.TrimSpace(plain)) > 0 &&
			!strings.Contains(plain, "New findings") && !strings.Contains(plain, "resolved") &&
			!strings.Contains(plain, "findings in") && !strings.Contains(plain, "STILL OPEN") &&
			!strings.Contains(plain, "RESOLVED") && !strings.Contains(plain, "NEW") &&
			!strings.Contains(plain, "↑/k") && !strings.Contains(plain, "────") {
			findings[len(findings)-1] = append(findings[len(findings)-1], plain)
		}
	}
	return findings
}

// TestReviewFindingRowsFitContentWidth is the regression test for the review
// dialog's wrapping glitch. A finding row used to be truncated to the dialog's
// content width and then rendered with a padded style, so the row was wider
// than the box and lipgloss hard-wrapped its tail mid-word onto an unindented
// line at the border. Every rendered line must fit the content area exactly.
func TestReviewFindingRowsFitContentWidth(t *testing.T) {
	t.Parallel()

	for _, width := range []int{98, 76, 28} {
		d := longReview()
		for i, f := range d.result.Findings {
			for _, selected := range []bool{false, true} {
				out := d.renderFinding(f, selected, width)
				for j, line := range strings.Split(out, "\n") {
					if w := lipgloss.Width(line); w != width {
						t.Errorf("width %d finding %d selected=%v line %d is %d cells, want %d:\n%q",
							width, i, selected, j, w, width, ansi.Strip(line))
					}
				}
			}
		}
	}
}

// TestReviewFindingRowsWrapNotTruncate checks that a long message wraps at
// word boundaries with a hanging indent, and that no word is torn in half.
func TestReviewFindingRowsWrapNotTruncate(t *testing.T) {
	t.Parallel()

	d := longReview()
	for _, width := range []int{98, 76} {
		for _, f := range d.result.Findings {
			if lipgloss.Width(f.Message) < 60 {
				continue // short findings stay on one line by design
			}
			out := d.renderFinding(f, false, width)
			lines := strings.Split(ansi.Strip(out), "\n")
			if len(lines) < 2 {
				t.Errorf("width %d: %q did not wrap on a long message", width, f.Message)
				continue
			}
			if !strings.HasPrefix(lines[0], "   ERROR ") && !strings.HasPrefix(lines[0], "   WARN  ") &&
				!strings.HasPrefix(lines[0], "   NOTE  ") {
				t.Errorf("width %d: first line lost its inset tag: %q", width, lines[0])
			}
			for _, line := range lines[1:] {
				if got := len(line) - len(strings.TrimLeft(line, " ")); got < 9 {
					t.Errorf("width %d: wrapped line is not indented past the tag column (%d spaces): %q",
						width, got, line)
				}
				if strings.HasSuffix(line, "…") {
					t.Errorf("width %d: row was truncated instead of wrapped: %q", width, line)
				}
			}

			// The rendered block must contain the message as a contiguous
			// run of whole words, in order: a mid-word break or a lost word
			// shows up as a mismatch here.
			var got []string
			for _, line := range lines {
				got = append(got, strings.Fields(line)...)
			}
			want := strings.Fields(f.Message)
			if !containsRun(got, want) {
				t.Errorf("width %d: message was torn:\n got: %q\nwant: %q", width, strings.Join(got, " "), strings.Join(want, " "))
			}
		}
	}
}

// TestReviewLongPathKeepsMessage checks a deep path is shortened from the
// left, keeping the line number, and that the message still has room to wrap
// instead of one word per line.
func TestReviewLongPathKeepsMessage(t *testing.T) {
	t.Parallel()

	loc := "internal/agent/tools/very/deeply/nested/package/implementation_file_with_a_long_name.go:912"
	if got := shortenLocation("store.go:22", 30); got != "store.go:22" {
		t.Errorf("short location changed: %q", got)
	}
	if got := shortenLocation(loc, 20); !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, ":912") || lipgloss.Width(got) != 20 {
		t.Errorf("long location = %q, want a 20-cell tail ending in :912", got)
	}
	if got := shortenLocation("internal/deep/name.go:3", 18); got != "…/name.go:3" {
		t.Errorf("nested location = %q, want …/name.go:3", got)
	}

	d := longReview()
	f := d.result.Findings[1]
	out := d.renderFinding(f, false, 76)
	lines := strings.Split(ansi.Strip(out), "\n")

	if !strings.Contains(lines[0], ":912") {
		t.Errorf("long path lost its line number: %q", lines[0])
	}
	joined := strings.Join(lines, " ")
	for _, word := range strings.Fields(f.Message) {
		if !strings.Contains(joined, word) {
			t.Errorf("message word %q missing after wrapping:\n%s", word, strings.Join(lines, "\n"))
		}
	}
}

// TestReviewDialogFitsTerminal renders the whole dialog at the sizes the
// review runs in and checks nothing spills past the dialog's own width.
func TestReviewDialogFitsTerminal(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		area  int
		width int
	}{
		{"140x45", 140, 100},
		{"100x24", 100, 98},
		{"80x20", 80, 78},
		{"narrow", 32, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := longReview()
			d.width = tc.width
			body := d.dialogContent()
			if body == "" {
				t.Fatal("empty dialog")
			}
			for i, line := range strings.Split(body, "\n") {
				if w := lipgloss.Width(line); w > tc.width {
					t.Errorf("line %d is %d cells wide, over the %d-cell dialog:\n%s",
						i, w, tc.width, ansi.Strip(line))
				}
				if w := lipgloss.Width(line); w > tc.area {
					t.Errorf("line %d is %d cells wide, over the %d-column terminal", i, w, tc.area)
				}
			}
			if tc.width >= 78 {
				for _, row := range d.rows {
					if row.finding == nil && row.section != "" && !strings.Contains(ansi.Strip(body), row.section) {
						t.Errorf("section %q missing from the re-review dialog", row.section)
					}
				}
			}
			found := findingLines(body)
			var wantFindings int
			for _, row := range d.rows {
				if row.finding != nil {
					wantFindings++
				}
			}
			if len(found) != wantFindings {
				t.Errorf("found %d finding blocks, want %d:\n%s", len(found), wantFindings, ansi.Strip(body))
			}
		})
	}
}
