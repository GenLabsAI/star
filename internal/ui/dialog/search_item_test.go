package dialog

import (
	"strings"
	"testing"

	"github.com/charmbracelet/crush/internal/search"
	"github.com/charmbracelet/crush/internal/ui/list"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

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
// the age ending at the row's right edge.
func TestSearchItemColumnsLineUp(t *testing.T) {
	t.Parallel()

	sty := styles.CharmtonePantera()
	const width = 108

	results := []search.Result{
		{PartLabel: "your message", Snippet: "the {{migration}} happy path", SessionTitle: "Migrating the billing schema", Time: 1000},
		{PartLabel: "agent answer", Snippet: "re-inserts the {{migration}} row", SessionTitle: "Migrating the billing schema", Time: 1000},
		{PartLabel: "tool output", Snippet: "{{migrations}} applied", SessionTitle: "Deploy checklist for Friday", Time: 1000},
	}

	snippetStarts := make([]int, 0, len(results))
	for _, result := range results {
		item := &SearchItem{Versioned: list.NewVersioned(), Result: result, t: &sty, cache: make(map[int]string)}
		line := ansi.Strip(item.Render(width))

		require.Equal(t, width, ansi.StringWidth(line), "row must fill the dialog's content width")
		require.True(t, strings.HasSuffix(line, " "), "row must keep its closing inset")
		require.Contains(t, line, result.PartLabel+"  ", "label must be followed by a clear gap")

		label := strings.Index(line, result.PartLabel)
		require.GreaterOrEqual(t, label, 0)
		start := label + ansi.StringWidth(result.PartLabel) + searchLabelGap
		require.Less(t, start, len(line))
		for strings.HasPrefix(line[start:], " ") {
			start++
		}
		snippetStarts = append(snippetStarts, start)

		require.True(t, strings.HasSuffix(strings.TrimSuffix(line, " "), compactAgo(result.Time)),
			"age must end at the dialog's edge")
	}
	for _, start := range snippetStarts[1:] {
		require.Equal(t, snippetStarts[0], start, "every snippet must start in the same column")
	}

	// The selected row keeps the same columns, only highlighted, and its
	// marker has a column of its own.
	plain := &SearchItem{Versioned: list.NewVersioned(), Result: results[0], t: &sty, cache: make(map[int]string)}
	sel := &SearchItem{Versioned: list.NewVersioned(), Result: results[0], t: &sty, cache: make(map[int]string)}
	sel.SetFocused(true)
	plainLine := ansi.Strip(plain.Render(width))
	selLine := ansi.Strip(sel.Render(width))
	require.Equal(t, width, ansi.StringWidth(selLine))
	require.Equal(t, plainLine[:1]+">"+plainLine[2:], selLine,
		"selecting a row must change the marker only")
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
