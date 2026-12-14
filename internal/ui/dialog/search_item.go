package dialog

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/crush/internal/search"
	"github.com/charmbracelet/crush/internal/ui/list"
	"github.com/charmbracelet/crush/internal/ui/styles"
	"github.com/charmbracelet/x/ansi"
)

// SearchItem wraps a search.Result to implement the list item interfaces.
//
// One row answers "is that the one?" without opening the session: which part
// of it matched, the line around the match with the matched words visible, the
// session title and when it happened.
type SearchItem struct {
	*list.Versioned
	search.Result
	t       *styles.Styles
	focused bool
	cache   map[int]string
}

var (
	_ list.FilterableItem = (*SearchItem)(nil)
	_ list.Focusable      = (*SearchItem)(nil)
)

// The row is laid out in fixed columns, so every row's text starts and ends in
// the same place and the eye can run down one column instead of guessing where
// the snippet begins.
const (
	// searchPartWidth is the width of the part label column. It fits the
	// widest label ("your message").
	searchPartWidth = 12
	// searchLabelGap is the space between the label and its snippet. Two
	// cells stop the label and the text from reading as one word.
	searchLabelGap = 2
	// searchMarkerWidth is the selection marker's own column, kept on every
	// row so the text does not move sideways when a row is selected.
	searchMarkerWidth = 1
	// searchAgeWidth fits the longest age ("just now"). The age is right
	// aligned in it, so every age ends at the dialog's edge.
	searchAgeWidth = 8
	// searchMinSnippet is the fewest cells a snippet keeps. The title gives
	// way first, then the age, rather than squeezing the snippet to nothing.
	searchMinSnippet = 16
	// searchMinTitle is the fewest cells worth printing a title in.
	searchMinTitle = 10
	// searchMaxTitle caps the title column on a wide dialog.
	searchMaxTitle = 40
	// searchInset keeps one cell clear on each side of the row, so its
	// highlight lines up with the title bar above it.
	searchInset = 1
)

// newSearchItems builds the list rows for the given results, keeping one row
// per distinct title and excerpt. The ranking already collapses these, but a
// server on an older version does not, and dozens of rows reading exactly the
// same are useless to pick from.
func newSearchItems(sty *styles.Styles, results []search.Result) []list.FilterableItem {
	items := make([]list.FilterableItem, 0, len(results))
	seen := make(map[string]struct{}, len(results))
	for _, result := range results {
		key := sanitizeLine(result.SessionTitle) + "\x00" + sanitizeLine(result.Snippet)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		items = append(items, &SearchItem{
			Versioned: list.NewVersioned(),
			Result:    result,
			t:         sty,
			cache:     make(map[int]string),
		})
	}
	return items
}

// Filter returns the filterable value: the words a hit is about, its part and
// its session, so the dialog's own filter stays useful.
func (s *SearchItem) Filter() string {
	return s.Result.SessionTitle + " " + s.Result.PartLabel + " " + search.PlainSnippet(s.Result.Snippet)
}

// ID returns the unique identifier.
func (s *SearchItem) ID() string {
	return s.Result.SessionID + ":" + s.Result.MessageID + ":" + s.Result.Part
}

// sanitizeLine makes text safe to draw on a single dialog row.
//
// Tabs matter most: terminals expand them to the next tab stop, but width
// measurement counts them differently, so a row containing one overflows the
// width it was truncated to and wraps. Newlines split a row in two, other
// control characters corrupt it, and ANSI escapes from indexed tool output
// would leak colors into the dialog, so all of them are stripped or folded
// into single spaces.
func sanitizeLine(text string) string {
	text = ansi.Strip(text)
	text = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f':
			return ' '
		case r < 0x20 || r == 0x7f:
			return -1
		}
		return r
	}, text)
	return strings.Join(strings.Fields(text), " ")
}

// compactAgo says when a hit happened in as few columns as it can.
//
// A row already carries a part label and a line of context, so the session
// title needs the rest of the width. "3d ago" answers "when" at a glance and
// leaves room for the title that "2026-12-10 14:05" would eat.
func compactAgo(unix int64) string {
	d := time.Since(time.Unix(unix, 0))
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	case d < 5*7*24*time.Hour:
		return fmt.Sprintf("%dw ago", int(d.Hours()/(24*7)))
	default:
		return time.Unix(unix, 0).Format("Jan 2")
	}
}

// searchPiece is one run of a snippet: either plain text or a word that
// matched. Snippets mark the matched words with {{ }}.
type searchPiece struct {
	text string
	mark bool
}

// markedPieces splits a snippet on its {{ }} marks.
func markedPieces(snippet string) []searchPiece {
	var pieces []searchPiece
	rest := snippet
	for rest != "" {
		open := strings.Index(rest, "{{")
		end := -1
		if open >= 0 {
			end = strings.Index(rest[open+2:], "}}")
		}
		if open < 0 || end < 0 {
			pieces = append(pieces, searchPiece{text: rest})
			break
		}
		if open > 0 {
			pieces = append(pieces, searchPiece{text: rest[:open]})
		}
		pieces = append(pieces, searchPiece{
			text: rest[open+2 : open+2+end],
			mark: true,
		})
		rest = rest[open+2+end+2:]
	}
	return pieces
}

// renderSnippet draws a snippet in exactly width cells: the matched words
// stand out, the rest keeps the row's colour, and the background is painted
// per piece so the selected row's highlight has no seams in it.
func renderSnippet(snippet string, width int, row, mark lipgloss.Style) string {
	if width <= 0 {
		return ""
	}
	var b strings.Builder
	left := width
	for _, piece := range markedPieces(snippet) {
		if left <= 0 {
			break
		}
		text := piece.text
		if ansi.StringWidth(text) > left {
			text = ansi.Truncate(text, left, "…")
			left = 0
		} else {
			left -= ansi.StringWidth(text)
		}
		style := row
		if piece.mark {
			style = mark
		}
		b.WriteString(style.Render(text))
	}
	if left > 0 {
		b.WriteString(row.Render(strings.Repeat(" ", left)))
	}
	return b.String()
}

// Render returns the string representation of the search item.
//
// The columns are: a marker, the part label, the snippet, the session title
// and the age. Each one starts where the row above it starts, and the age ends
// at the dialog's edge, so a list of rows reads as a table.
func (s *SearchItem) Render(width int) string {
	if width <= 2*searchInset {
		return ""
	}

	snippet := sanitizeLine(s.Result.Snippet)
	title := sanitizeLine(s.Result.SessionTitle)
	when := ""
	if s.Result.Time > 0 {
		when = compactAgo(s.Result.Time)
	}

	// No side padding: the row owns its whole band, so the highlight is one
	// piece and its edges are the dialog's own edges.
	rowStyle := s.t.Dialog.NormalItem.UnsetPadding()
	labelStyle := s.t.Dialog.Sessions.InfoBlurred
	titleStyle := s.t.Dialog.TitleText
	marker := " "
	if s.focused {
		rowStyle = s.t.Dialog.SelectedItem.UnsetPadding()
		labelStyle = s.t.Dialog.Sessions.InfoFocused
		titleStyle = rowStyle.Bold(true)
		marker = ">"
	}
	markStyle := rowStyle.Foreground(lipgloss.Color("3"))

	// The selection marker, a space, the label column and the gap after it
	// are the same on every row.
	prefix := searchMarkerWidth + 1 + searchPartWidth + searchLabelGap
	bandWidth := width - 2*searchInset

	// The age and the title are right-hand columns. They step aside on a
	// narrow dialog so the snippet never disappears.
	ageWidth := 0
	if when != "" && bandWidth >= prefix+searchMinSnippet+1+searchAgeWidth {
		ageWidth = searchAgeWidth
	}
	titleWidth := 0
	if title != "" && ageWidth > 0 {
		room := bandWidth - prefix - searchMinSnippet - 1 - ageWidth - 1
		if room >= searchMinTitle {
			// The snippet is what the row is for, so the title never takes
			// more than a third of the row.
			titleWidth = min(room, max(searchMinTitle, bandWidth/3), searchMaxTitle)
		}
	}
	right := 0
	if ageWidth > 0 {
		right = 1 + ageWidth
	}
	if titleWidth > 0 {
		// Two cells after the snippet, so a cut snippet ends clearly before
		// the title starts rather than on top of it.
		right += titleWidth + 2
	}
	snippetWidth := max(0, bandWidth-prefix-right)

	pad := func(n int) string {
		if n <= 0 {
			return ""
		}
		return rowStyle.Render(strings.Repeat(" ", n))
	}
	label := ansi.Truncate(s.Result.PartLabel, searchPartWidth, "…")
	label += strings.Repeat(" ", max(0, searchPartWidth-ansi.StringWidth(label)))

	var b strings.Builder
	b.WriteString(pad(searchInset))
	b.WriteString(rowStyle.Render(marker))
	b.WriteString(pad(1))
	b.WriteString(labelStyle.Inherit(rowStyle).Render(label))
	b.WriteString(pad(searchLabelGap))
	b.WriteString(renderSnippet(snippet, snippetWidth, rowStyle, markStyle))
	if titleWidth > 0 {
		b.WriteString(pad(2))
		shown := ansi.Truncate(title, titleWidth, "…")
		b.WriteString(titleStyle.Render(shown))
		b.WriteString(pad(titleWidth - ansi.StringWidth(shown)))
	}
	if ageWidth > 0 {
		b.WriteString(pad(1))
		age := ansi.Truncate(when, ageWidth, "…")
		b.WriteString(pad(ageWidth - ansi.StringWidth(age)))
		b.WriteString(labelStyle.Inherit(rowStyle).Render(age))
	}
	b.WriteString(pad(searchInset))

	// A very narrow dialog can still ask for more columns than it has; cut
	// the row rather than let it wrap.
	return ansi.Truncate(b.String(), width, "")
}

// SetFocused sets the focus state.
func (s *SearchItem) SetFocused(v bool) {
	s.focused = v
}

// Finished implements list.Item.
func (s *SearchItem) Finished() bool {
	return true
}
