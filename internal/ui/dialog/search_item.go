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

// searchPartWidth is the column the part label ("your message") occupies.
const searchPartWidth = 13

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

// Render returns the string representation of the search item.
func (s *SearchItem) Render(width int) string {
	snippet := sanitizeLine(s.Result.Snippet)
	title := sanitizeLine(s.Result.SessionTitle)
	when := ""
	if s.Result.Time > 0 {
		when = compactAgo(s.Result.Time)
	}

	style := s.t.Dialog.NormalItem
	if s.focused {
		style = s.t.Dialog.SelectedItem
	}
	labelStyle := s.t.Dialog.Sessions.InfoBlurred
	infoStyle := s.t.Dialog.Sessions.InfoBlurred
	if s.focused {
		labelStyle = s.t.Dialog.Sessions.InfoFocused
		infoStyle = s.t.Dialog.Sessions.InfoFocused
	}

	// One column is kept back so a full row never touches the border.
	lineWidth := max(0, width-style.GetHorizontalFrameSize()-1)

	// The title gives way to the age: "when" stays readable even when the
	// session title is long, because a truncated "1…" says nothing at all.
	info := title
	if maxInfo := min(lineWidth*2/5, 48); maxInfo > 2 {
		if when != "" && info != "" {
			budget := maxInfo - 2 - 2 - lipgloss.Width(when)
			info = ansi.Truncate(info, max(0, budget), "…") + " · " + when
		} else if when != "" {
			info = when
		} else {
			info = ansi.Truncate(info, max(0, maxInfo-2), "…")
		}
	}
	var infoWidth int
	var infoText string
	if info != "" {
		infoText = infoStyle.Render(" " + info + " ")
		infoWidth = lipgloss.Width(infoText)
	}

	label := fmt.Sprintf("%-*s", searchPartWidth, s.Result.PartLabel)
	labelText := labelStyle.Render(label)
	labelWidth := lipgloss.Width(labelText)

	marked := strings.ReplaceAll(snippet, "{{", "\x1b[33m")
	marked = strings.ReplaceAll(marked, "}}", "\x1b[39m")
	marked = ansi.Truncate(marked, max(0, lineWidth-infoWidth-labelWidth), "…")

	markedWidth := ansi.StringWidth(marked)
	gap := strings.Repeat(" ", max(0, lineWidth-markedWidth-infoWidth-labelWidth))

	return style.Render(labelText + marked + gap + infoText)
}

// SetFocused sets the focus state.
func (s *SearchItem) SetFocused(v bool) {
	s.focused = v
}

// Finished implements list.Item.
func (s *SearchItem) Finished() bool {
	return true
}
