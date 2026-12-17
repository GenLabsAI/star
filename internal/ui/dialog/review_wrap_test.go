package dialog

import (
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/review"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

// longPane returns a finished review pane whose findings wrap and include a
// deep path long enough to squeeze the title column.
func longPane(t *testing.T) *Review {
	t.Helper()
	pane := NewReview(common.DefaultCommon(nil), review.Changes)
	findings := []review.Finding{
		{
			Severity: review.Blocker,
			Title:    "Path traversal vulnerability allows reading files outside /srv/files using unvalidated query input from the request",
			File:     "handler.go",
			Line:     14,
		},
		{
			Severity: review.Major,
			Title:    "Concurrency bug: the mutex is declared but never locked when accessing shared state",
			File:     "internal/agent/tools/very/deeply/nested/package/implementation_file_with_a_long_name.go",
			Line:     912,
		},
		{
			Severity: review.Minor,
			Title:    "Sensitivity leak: Get logs the API key to the log, risking exposure of credentials in shared log storage",
			File:     "store.go",
			Line:     44,
		},
	}
	for _, f := range findings {
		require.True(t, pane.AddFinding(normalizeFinding(f)))
	}
	pane.SetDone()
	return pane
}

func normalizeFinding(f review.Finding) review.Finding {
	f.ID = review.FindingID(f.File, f.Title)
	return f
}

// TestReviewPaneFindingRowsFitContentWidth is the regression test for the
// review pane's wrapping glitch. Every rendered line must fit the row width
// exactly, with the selection background intact.
func TestReviewPaneFindingRowsFitContentWidth(t *testing.T) {
	t.Parallel()

	pane := longPane(t)
	for _, width := range []int{94, 74, 26} {
		for i := range pane.findings {
			for _, selected := range []bool{false, true} {
				if selected {
					pane.cursor = i
				}
				out := pane.findingRow(i, width)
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

// TestReviewPaneFindingRowsWrapNotTruncate checks that a long title wraps at
// word boundaries with a hanging indent, and that no word is torn in half.
func TestReviewPaneFindingRowsWrapNotTruncate(t *testing.T) {
	t.Parallel()

	pane := longPane(t)
	for _, width := range []int{94, 74} {
		for _, f := range pane.findings {
			if lipgloss.Width(f.Title) < 60 {
				continue
			}
			var out string
			for i := range pane.findings {
				if pane.findings[i].ID == f.ID {
					out = pane.findingRow(i, width)
				}
			}
			lines := strings.Split(ansi.Strip(out), "\n")
			require.Greater(t, len(lines), 1, "width %d: %q did not wrap", width, f.Title)
			for _, line := range lines[1:] {
				if got := len(line) - len(strings.TrimLeft(line, " ")); got < 10 {
					t.Errorf("width %d: wrapped line is not indented under the title column (%d spaces): %q",
						width, got, line)
				}
				if strings.HasSuffix(strings.TrimSpace(line), "…") {
					t.Errorf("width %d: row was truncated instead of wrapped: %q", width, line)
				}
			}
			var got []string
			for i, line := range lines {
				for _, field := range strings.Fields(line) {
					// The location token sits at the end of the first line,
					// between the first and second wrapped title lines.
					if i == 0 && f.Line > 0 && strings.HasSuffix(field, ":"+strconv.Itoa(f.Line)) {
						continue
					}
					got = append(got, field)
				}
			}
			// The title appears as a contiguous run of whole words in order.
			titleWords := strings.Fields(f.Title)
			if !containsWordRun(got, titleWords) {
				t.Errorf("width %d: title was torn:\n got: %q\nwant: %q", width, strings.Join(got, " "), strings.Join(titleWords, " "))
			}
		}
	}
}

func containsWordRun(got, want []string) bool {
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

// TestReviewPaneLongPathKeepsTitle checks a deep path is shortened from the
// left, keeping the line number, and that the title still has room to wrap.
func TestReviewPaneLongPathKeepsTitle(t *testing.T) {
	t.Parallel()

	loc := "internal/agent/tools/very/deeply/nested/package/implementation_file_with_a_long_name.go:912"
	require.Equal(t, "store.go:22", shortenLocation("store.go:22", 30))
	got := shortenLocation(loc, 20)
	require.True(t, strings.HasPrefix(got, "…"))
	require.True(t, strings.HasSuffix(got, ":912"))
	require.Equal(t, 20, lipgloss.Width(got))
	require.Equal(t, "…/name.go:3", shortenLocation("internal/deep/name.go:3", 18))

	pane := longPane(t)
	f := pane.findings[1]
	out := pane.findingRow(1, 74)
	lines := strings.Split(ansi.Strip(out), "\n")
	require.Contains(t, lines[0], ":912")
	joined := strings.Join(lines, " ")
	for _, word := range strings.Fields(f.Title) {
		require.Contains(t, joined, word)
	}
}

// TestReviewPaneFitsTerminal renders the whole pane at the sizes the review
// runs in and checks nothing spills past the pane or the terminal.
func TestReviewPaneFitsTerminal(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		area   int
		height int
	}{
		{"140x45", 140, 45},
		{"100x24", 100, 24},
		{"80x20", 80, 20},
		{"narrow", 32, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pane := longPane(t)
			total, inner := pane.dialogWidth(tc.area)
			require.LessOrEqual(t, total, tc.area)
			body := pane.renderDialog(total, inner, tc.height)
			require.NotEmpty(t, body)
			for i, line := range strings.Split(body, "\n") {
				w := lipgloss.Width(line)
				require.LessOrEqual(t, w, total, "line %d over %d-cell pane: %s", i, total, ansi.Strip(line))
				require.LessOrEqual(t, w, tc.area, "line %d over %d-column terminal: %s", i, tc.area, ansi.Strip(line))
			}
		})
	}
}

// TestReviewPaneDedupesRewordedFinding checks a reworded finding arriving in
// the live stream is treated as the same row, not added beside the original.
func TestReviewPaneDedupesRewordedFinding(t *testing.T) {
	t.Parallel()

	pane := NewReview(common.DefaultCommon(nil), review.Changes)
	pane.AddFinding(normalizeFinding(review.Finding{
		Severity: review.Major,
		Title:    "Store methods access the items map without holding the mutex, causing a data race.",
		File:     "store.go",
		Line:     17,
	}))
	added := pane.AddFinding(normalizeFinding(review.Finding{
		Severity: review.Blocker,
		Title:    "Data race: Range and Get access shared items map without holding s.mu",
		File:     "store.go",
		Line:     41,
	}))
	require.False(t, added)
	require.Len(t, pane.Findings(), 1)
}

// A completion key event is a no-op before the pane finishes; making sure no
// accidental fix is sent keeps the live-pane key guard covered here too.
func TestReviewPaneNoFixBeforeDone(t *testing.T) {
	t.Parallel()

	pane := NewReview(common.DefaultCommon(nil), review.Changes)
	pane.AddFinding(normalizeFinding(review.Finding{Severity: review.Major, Title: "One", File: "a.go", Line: 1}))
	require.Nil(t, pane.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter}))
}
