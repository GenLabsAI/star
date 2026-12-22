package search

import (
	"strings"
	"time"
	"unicode"
)

// Filter tokens a query can carry. They are words in the search box, so the
// terminal, Star Desktop and the TUI all narrow a search the same way, without
// a separate filter form. An unknown value leaves the word in the query text,
// so a typo in a filter never silently hides results.
const (
	// FilterSince keeps hits newer than a rough time: today, week, month,
	// year, a Go duration such as 24h or 168h, or a date 2026-12-01.
	FilterSince = "since:"
	// FilterSource picks local or cloud sessions. "all" asks for both.
	FilterSource = "source:"
	// FilterProject keeps hits whose project path contains the text.
	FilterProject = "project:"
)

// Source names a hit's home. Local is this machine's database. Cloud is the
// account's other sessions, which need an account API route that does not
// exist yet; see internal/cloud.
const (
	SourceLocal = "local"
	SourceCloud = "cloud"
)

// Query is a user's search, parsed once and shared by every surface: the
// words to match, the filters that narrow them, and whether the words carry
// enough meaning to search at all.
type Query struct {
	// Raw is the query exactly as the user typed it.
	Raw string
	// Text is the query with filter tokens removed: the words to find.
	Text string
	// Words is Text split into lowercase words, punctuation dropped. It is
	// the phrase a whole-query match looks for.
	Words []string
	// Terms is Words without the common words that would flood a search.
	Terms []string
	// Since is the oldest hit to keep, in Unix seconds. Zero keeps all.
	Since int64
	// Sources is the set of sources to search. Local only unless the user
	// asked for more.
	Sources []string
	// Project narrows hits to a project whose path contains this text.
	Project string
	// AllCommon reports that every word is a common word, so nothing was
	// searched. Callers say so instead of showing an empty list.
	AllCommon bool
}

// Empty reports that the query has nothing to search for.
func (q Query) Empty() bool {
	return len(q.Terms) == 0
}

// WantsLocal reports whether this machine's database is part of the search.
func (q Query) WantsLocal() bool {
	if len(q.Sources) == 0 {
		return true
	}
	for _, s := range q.Sources {
		if s == SourceLocal {
			return true
		}
	}
	return false
}

// WantsCloud reports whether the account's cloud sessions are part of the
// search. Nothing fills them yet; callers print why.
func (q Query) WantsCloud() bool {
	for _, s := range q.Sources {
		if s == SourceCloud {
			return true
		}
	}
	return false
}

// commonWords carry no signal in a coding session: they appear in almost every
// message, so matching them returns the whole archive. Dropping them is what
// keeps "how do i fix the timeout" from returning a thousand rows.
var commonWords = map[string]struct{}{
	"a": {}, "about": {}, "after": {}, "again": {}, "against": {}, "all": {},
	"also": {}, "am": {}, "an": {}, "and": {}, "any": {}, "are": {}, "as": {},
	"at": {}, "be": {}, "because": {}, "been": {}, "before": {}, "being": {},
	"but": {}, "by": {}, "can": {}, "could": {}, "did": {}, "do": {}, "does": {},
	"doing": {}, "done": {}, "don": {}, "down": {}, "each": {}, "even": {},
	"for": {}, "from": {}, "further": {}, "get": {}, "got": {}, "had": {},
	"has": {}, "have": {}, "having": {}, "he": {}, "her": {}, "here": {},
	"him": {}, "his": {}, "how": {}, "i": {}, "if": {}, "in": {}, "into": {},
	"is": {}, "it": {}, "its": {}, "just": {}, "let": {}, "like": {}, "me": {},
	"more": {}, "most": {}, "my": {}, "no": {}, "nor": {}, "not": {}, "now": {},
	"of": {}, "off": {}, "on": {}, "once": {}, "only": {}, "or": {}, "other": {},
	"our": {}, "out": {}, "over": {}, "own": {}, "same": {}, "she": {},
	"should": {}, "so": {}, "some": {}, "still": {}, "such": {}, "than": {},
	"that": {}, "the": {}, "their": {}, "them": {}, "then": {}, "there": {},
	"these": {}, "they": {}, "this": {}, "those": {}, "to": {}, "too": {},
	"under": {}, "up": {}, "us": {}, "very": {}, "was": {}, "we": {}, "were": {},
	"what": {}, "when": {}, "where": {}, "which": {}, "while": {}, "who": {},
	"why": {}, "will": {}, "with": {}, "would": {}, "you": {}, "your": {},
}

// ParseQuery reads a raw search and separates the words from the filters.
//
// Filter words are ordinary words so typing stays one box: "since:week
// migration" finds last week's migration work. A filter value that does not
// parse stays in the text, because dropping a word the user typed would hide
// results for no visible reason.
func ParseQuery(raw string, now time.Time) Query {
	q := Query{Raw: raw}
	var text []string
	for _, field := range strings.Fields(raw) {
		lower := strings.ToLower(field)
		switch {
		case strings.HasPrefix(lower, FilterSince):
			if since, ok := ParseSince(strings.TrimPrefix(lower, FilterSince), now); ok {
				q.Since = since
				continue
			}
		case strings.HasPrefix(lower, FilterSource):
			if sources, ok := ParseSources(strings.TrimPrefix(lower, FilterSource)); ok {
				q.Sources = sources
				continue
			}
		case strings.HasPrefix(lower, FilterProject):
			if value := strings.TrimSpace(field[len(FilterProject):]); value != "" {
				q.Project = value
				continue
			}
		}
		text = append(text, field)
	}

	q.Text = strings.Join(text, " ")
	q.Words = wordsOf(q.Text)
	for _, word := range q.Words {
		if _, common := commonWords[word]; common {
			continue
		}
		q.Terms = append(q.Terms, word)
	}
	q.AllCommon = len(q.Terms) == 0 && len(q.Words) > 0
	return q
}

// ParseSince turns a rough time into the oldest Unix second to keep. It is
// exported so a command flag and a `since:` word mean exactly the same thing.
func ParseSince(value string, now time.Time) (int64, bool) {
	switch value {
	case "today":
		y, m, d := now.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, now.Location()).Unix(), true
	case "week":
		return now.Add(-7 * 24 * time.Hour).Unix(), true
	case "month":
		return now.Add(-30 * 24 * time.Hour).Unix(), true
	case "year":
		return now.Add(-365 * 24 * time.Hour).Unix(), true
	}
	if d, err := time.ParseDuration(value); err == nil && d > 0 {
		return now.Add(-d).Unix(), true
	}
	if day, err := time.ParseInLocation("2006-01-02", value, now.Location()); err == nil {
		return day.Unix(), true
	}
	return 0, false
}

// ParseSources reads a comma-separated source list. "all" asks for both.
func ParseSources(value string) ([]string, bool) {
	var sources []string
	for _, part := range strings.Split(value, ",") {
		switch strings.TrimSpace(part) {
		case "", "all":
			sources = append(sources, SourceLocal, SourceCloud)
		case SourceLocal:
			sources = append(sources, SourceLocal)
		case SourceCloud:
			sources = append(sources, SourceCloud)
		default:
			return nil, false
		}
	}
	if len(sources) == 0 {
		return nil, false
	}
	return sources, true
}

// SinceValue formats a Unix second as the filter token a caller can print, so
// the terminal and Star Desktop show filters the same way.
func SinceValue(unix int64) string {
	if unix <= 0 {
		return ""
	}
	return time.Unix(unix, 0).Format("2006-01-02")
}

// wordsOf splits text into lowercase words. Letters and numbers make a word;
// everything else, including code punctuation, separates them.
func wordsOf(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
}
