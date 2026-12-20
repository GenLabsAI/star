package dialog

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/search"
	"github.com/charmbracelet/crush/internal/ui/list"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

// TestSearchListHeightStaysPutAsSelectionMoves guards the window against
// jumping: the selected row is two lines and the row it left is one again, so
// the list is exactly as tall before and after the user moves to another hit.
func TestSearchListHeightStaysPutAsSelectionMoves(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	results := []search.Result{
		{SessionID: "s1", SessionTitle: "Migrating the billing schema", PartLabel: "your message", Snippet: strings.Repeat("the migration happy path ", 12), Time: 1000},
		{SessionID: "s1", SessionTitle: "Migrating the billing schema", PartLabel: "agent answer", Snippet: strings.Repeat("re-inserts the migration row ", 12), Time: 1000},
		{SessionID: "s2", SessionTitle: "Deploy checklist for Friday", PartLabel: "tool output", Snippet: strings.Repeat("migrations applied without error ", 12), Time: 1000},
	}

	for _, width := range []int{80, 120, 160} {
		t.Run(fmt.Sprintf("%d columns", width), func(t *testing.T) {
			t.Parallel()

			var heights []int

			l := list.NewFilterableList(newSearchItems(&sty, results)...)
			// The dialog focuses its list, and a focused list is what marks
			// the selected row.
			l.Focus()
			l.SetGap(1)
			// Tall enough to show every row, so the count is the whole list.
			l.SetSize(width, 100)

			// Three one-line rows, a gap after each, and the one extra line
			// the selected row takes, whichever row is selected.
			const want = 3 + 3 + 1
			for idx := range results {
				l.SetSelected(idx)
				heights = append(heights, strings.Count(l.Render(), "\n")+1)
			}
			for _, h := range heights {
				require.Equal(t, want, h, "the list must stay the same height as the selection moves")
			}

			// Only the selected row grew: two lines for it, one for the rest.
			l.SetSelected(0)
			l.Render()
			require.Equal(t, 2, strings.Count(l.ItemAt(0).Render(width), "\n")+1)
			require.Equal(t, 1, strings.Count(l.ItemAt(1).Render(width), "\n")+1)
			require.Equal(t, 1, strings.Count(l.ItemAt(2).Render(width), "\n")+1)
		})
	}
}

// TestSearchItemRenderStaysOnOneLine guards the search dialog rows against
// the two-line wrapping bug. A tab in a snippet is expanded by the terminal
// but measured as narrower, so it pushed the row past its width; a newline or
// tab in a session title split the row outright.
func TestSearchItemRenderStaysOnOneLine(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	const width = 40

	tests := []struct {
		name   string
		result search.Result
	}{
		{
			name:   "tab in snippet",
			result: search.Result{Snippet: "func\tmain the migration", SessionTitle: "Migration work"},
		},
		{
			name:   "control characters in snippet",
			result: search.Result{Snippet: "the\x07 migration\x0b path", SessionTitle: "Migration work"},
		},
		{
			name:   "newline in title",
			result: search.Result{Snippet: "the migration", SessionTitle: "Migration\nwork"},
		},
		{
			name:   "tab in title",
			result: search.Result{Snippet: "the migration", SessionTitle: "Migration\twork"},
		},
		{
			name:   "ansi snippet",
			result: search.Result{Snippet: "\x1b[31mthe migration\x1b[0m path", SessionTitle: "Migration work"},
		},
		{
			name:   "wide snippet",
			result: search.Result{Snippet: strings.Repeat("日本語", 20), SessionTitle: "Wide"},
		},
		{
			name:   "long plain snippet",
			result: search.Result{Snippet: strings.Repeat("migration ", 20), SessionTitle: "Migration work"},
		},
		{
			name:   "long title and snippet",
			result: search.Result{Snippet: strings.Repeat("migration ", 20), SessionTitle: strings.Repeat("title ", 20)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			item := &SearchItem{
				Versioned: list.NewVersioned(),
				Result:    tt.result,
				t:         &sty,
				cache:     make(map[int]string),
			}
			out := item.Render(width)

			require.Equal(t, 0, strings.Count(out, "\n"), "row must render on a single line")
			require.NotContains(t, ansi.Strip(out), "\t", "row must not contain tabs")
			require.LessOrEqual(t, ansi.StringWidth(out), width, "row must not exceed its width")
		})
	}
}

// TestSearchItemColumnsLineUp guards the row layout: the same columns on every
// row, a clear gap after the label, the highlight across the whole row, and
// the age ending at the row's right edge. It runs at the three dialog widths
// the screenshots use, because the columns step aside differently on each.
func TestSearchItemColumnsLineUp(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()

	results := []search.Result{
		{PartLabel: "your message", Snippet: "the {{migration}} happy path through the billing schema and every foreign key that points at it, which the deploy rewrites twice before anybody checks the result", SessionTitle: "Migrating the billing schema", Time: 1000},
		{PartLabel: "agent answer", Snippet: "re-inserts the {{migration}} row after the deploy and then checks every foreign key", SessionTitle: "Migrating the billing schema", Time: 1000},
		{PartLabel: "tool output", Snippet: "{{migrations}} applied: twelve of them, no errors, and the schema now matches", SessionTitle: "Deploy checklist for Friday", Time: 1000},
	}

	for _, width := range []int{80, 120, 160} {
		t.Run(fmt.Sprintf("%d columns", width), func(t *testing.T) {
			t.Parallel()

			snippetStarts := make([]int, 0, len(results))
			for _, result := range results {
				item := &SearchItem{Versioned: list.NewVersioned(), Result: result, t: &sty, cache: make(map[int]string)}
				out := ansi.Strip(item.Render(width))
				require.Equal(t, 0, strings.Count(out, "\n"), "an unselected row is one line")

				require.Equal(t, width, ansi.StringWidth(out), "row must fill the dialog's content width")
				require.True(t, strings.HasSuffix(out, " "), "row must keep its closing inset")
				require.Contains(t, out, result.PartLabel+"  ", "label must be followed by a clear gap")

				label := strings.Index(out, result.PartLabel)
				require.GreaterOrEqual(t, label, 0)
				start := label + ansi.StringWidth(result.PartLabel) + searchLabelGap
				require.Less(t, start, len(out))
				for strings.HasPrefix(out[start:], " ") {
					start++
				}
				snippetStarts = append(snippetStarts, start)

				require.True(t, strings.HasSuffix(strings.TrimSuffix(out, " "), compactAgo(result.Time)),
					"age must end at the dialog's edge")
			}
			for _, start := range snippetStarts[1:] {
				require.Equal(t, snippetStarts[0], start, "every snippet must start in the same column")
			}

			// The selected row is one band over two lines: the first line keeps
			// every column and only gains the marker, and the second line puts
			// the rest of the snippet in the same snippet column.
			plain := &SearchItem{Versioned: list.NewVersioned(), Result: results[0], t: &sty, cache: make(map[int]string)}
			sel := &SearchItem{Versioned: list.NewVersioned(), Result: results[0], t: &sty, cache: make(map[int]string)}
			sel.SetFocused(true)
			require.NotEqual(t, plain.Version(), sel.Version(), "focus must invalidate the cached render")

			plainLine := ansi.Strip(plain.Render(width))
			selLines := strings.Split(ansi.Strip(sel.Render(width)), "\n")
			require.Len(t, selLines, 2, "the selected row is two lines")
			require.Equal(t, width, ansi.StringWidth(selLines[0]))
			require.Equal(t, width, ansi.StringWidth(selLines[1]))

			// Selecting changes the marker and nothing else on the first line:
			// the label, the snippet and the age keep their columns.
			require.Equal(t, plainLine[:1], selLines[0][:1])
			require.Equal(t, " ", plainLine[1:2])
			require.Equal(t, ">", selLines[0][1:2])
			require.Equal(t, strings.Index(plainLine, results[0].PartLabel), strings.Index(selLines[0], results[0].PartLabel), "label column must not move")
			require.True(t, strings.HasSuffix(strings.TrimSuffix(selLines[0], " "), compactAgo(results[0].Time)),
				"age must stay at the dialog's edge on the first line")

			// The second line starts in the snippet column, with the marker and
			// label columns left blank.
			firstWord := strings.Fields("the migration happy path")[0]
			snippetCol := strings.Index(selLines[0], firstWord)
			require.Greater(t, snippetCol, 0)
			rest := strings.TrimLeft(selLines[1], " ")
			require.NotEmpty(t, rest, "the second line carries the rest of the snippet")
			require.Equal(t, snippetCol, strings.Index(selLines[1], rest),
				"the second line must start in the snippet column")
			require.NotContains(t, selLines[1], ">", "the marker belongs to the first line")
		})
	}
}

// TestNewSearchItemsCollapsesIdenticalRows guards that results whose rows
// would read exactly the same are listed once instead of dozens of times.
func TestNewSearchItemsCollapsesIdenticalRows(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	results := []search.Result{
		{SessionID: "s1", SessionTitle: "Migration work", MessageID: "m1", Snippet: "the {{migration}} path"},
		{SessionID: "s2", SessionTitle: "Fork of Migration work", MessageID: "m2", Snippet: "the {{migration}} path"},
		{SessionID: "s3", SessionTitle: "Migration work", MessageID: "m3", Snippet: "the {{migration}} path"},
		{SessionID: "s4", SessionTitle: "Migration work", MessageID: "m4", Snippet: "another {{migration}}"},
	}

	items := newSearchItems(&sty, results)

	require.Len(t, items, 3)
	require.Equal(t, "m1", items[0].(*SearchItem).MessageID)
	require.Equal(t, "m2", items[1].(*SearchItem).MessageID)
	require.Equal(t, "m4", items[2].(*SearchItem).MessageID)
}
