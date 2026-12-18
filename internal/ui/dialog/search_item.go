package dialog

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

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
	return s.SessionTitle + " " + s.PartLabel + " " + search.PlainSnippet(s.Snippet)
}

// ID returns the unique identifier.
func (s *SearchItem) ID() string {
	return s.SessionID + ":" + s.MessageID + ":" + s.Part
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

// snippetCursor walks a marked snippet piece by piece, so a long one can be
// drawn across more than one row without losing its marks.
type snippetCursor struct {
	pieces []searchPiece
}

// remaining returns how many cells of snippet are still undrawn.
func (c *snippetCursor) remaining() int {
	total := 0
	for _, piece := range c.pieces {
		total += ansi.StringWidth(piece.text)
	}
	return total
}

// draw writes up to width cells of snippet into b and returns how many cells
// it used. A piece that does not fit is cut, and the rest of it stays at the
// front of the cursor for the next row.
func (c *snippetCursor) draw(b *strings.Builder, width int, row, mark lipgloss.Style) int {
	used := 0
	for width-used > 0 && len(c.pieces) > 0 {
		piece := c.pieces[0]
		if piece.text == "" {
			c.pieces = c.pieces[1:]
			continue
		}
		style := row
		if piece.mark {
			style = mark
		}
		if w := ansi.StringWidth(piece.text); w <= width-used {
			b.WriteString(style.Render(piece.text))
			used += w
			c.pieces = c.pieces[1:]
			continue
		}
		cut := ansi.Truncate(piece.text, width-used, "")
		b.WriteString(style.Render(cut))
		spent := ansi.StringWidth(cut)
		used += spent
		if spent == 0 {
			// A wide rune that does not fit in the last cell; leave it for
			// the row below rather than draw half of it.
			break
		}
		c.pieces[0].text = string([]rune(piece.text)[utf8.RuneCountInString(cut):])
	}
	return used
}

// renderSnippetLines draws a snippet across count rows of exactly width cells:
// the matched words stand out, the rest keeps the row's colour, and the
// background is painted per piece so the selected row's highlight has no seams
// in it. Only the last row gets an ellipsis when the snippet is longer.
func renderSnippetLines(snippet string, width, count int, row, mark lipgloss.Style) []string {
	if width <= 0 || count <= 0 {
		return nil
	}
	cursor := &snippetCursor{pieces: markedPieces(snippet)}
	lines := make([]string, 0, count)
	for i := range count {
		budget := width
		ellipsis := ""
		if i == count-1 && cursor.remaining() > width {
			budget = width - 1
			ellipsis = "…"
		}
		var b strings.Builder
		used := cursor.draw(&b, budget, row, mark)
		if ellipsis != "" {
			b.WriteString(row.Render(ellipsis))
			used++
		}
		if used < width {
			b.WriteString(row.Render(strings.Repeat(" ", width-used)))
		}
		lines = append(lines, b.String())
	}
	return lines
}

// Render returns the string representation of the search item.
//
// The columns are: a marker, the part label, the snippet, the session title
// and the age. Each one starts where the row above it starts, and the age ends
// at the dialog's edge, so a list of rows reads as a table.
//
// The selected row is two lines tall: the snippet keeps going under its own
// column, so the highlight is one band with a longer preview in it. The title
// and the age stay on the first line.
func (s *SearchItem) Render(width int) string {
	if width <= 2*searchInset {
		return ""
	}

	snippet := sanitizeLine(s.Snippet)
	title := sanitizeLine(s.SessionTitle)
	when := ""
	if s.Time > 0 {
		when = compactAgo(s.Time)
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
	label := ansi.Truncate(s.PartLabel, searchPartWidth, "…")
	label += strings.Repeat(" ", max(0, searchPartWidth-ansi.StringWidth(label)))

	// The selected row carries the snippet on two lines, so the reader sees
	// more of the message before opening it. A row with no snippet column
	// left stays one line rather than grow a blank band.
	lineCount := 1
	if s.focused && snippetWidth > 0 {
		lineCount = 2
	}
	snippetLines := renderSnippetLines(snippet, snippetWidth, lineCount, rowStyle, markStyle)

	var b strings.Builder
	b.WriteString(pad(searchInset))
	b.WriteString(rowStyle.Render(marker))
	b.WriteString(pad(1))
	b.WriteString(labelStyle.Inherit(rowStyle).Render(label))
	b.WriteString(pad(searchLabelGap))
	if len(snippetLines) > 0 {
		b.WriteString(snippetLines[0])
	}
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
	row := ansi.Truncate(b.String(), width, "")
	if len(snippetLines) < 2 {
		return row
	}

	// The second line keeps the columns: the same inset, the same blank
	// marker and label columns, the snippet under the first line's snippet,
	// and the title and age columns left clear. Both lines are one band, so
	// the highlight covers the pair without a seam between them.
	var next strings.Builder
	next.WriteString(pad(searchInset))
	next.WriteString(pad(prefix))
	next.WriteString(snippetLines[1])
	next.WriteString(pad(right + searchInset))
	return row + "\n" + ansi.Truncate(next.String(), width, "")
}

// SetFocused sets the focus state.
//
// Selecting a row restyles it and makes it two lines tall, so the version is
// bumped and the list drops its cached render. Without that the row would keep
// the height and the colours it had before the user moved to it.
func (s *SearchItem) SetFocused(v bool) {
	if s.focused == v {
		return
	}
	s.focused = v
	s.Bump()
}

// Finished implements list.Item.
func (s *SearchItem) Finished() bool {
	return true
}
