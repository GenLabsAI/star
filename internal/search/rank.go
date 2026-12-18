package search

import (
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Parts of a session a hit can come from. They are one vocabulary for every
// surface: the terminal, the TUI and Star Desktop all print [PartLabel].
const (
	// PartTitle is the session's own name.
	PartTitle = "title"
	// PartMessage is text the user typed.
	PartMessage = "message"
	// PartAnswer is text the agent wrote.
	PartAnswer = "answer"
	// PartCommand is a shell command, or the input of a tool call.
	PartCommand = "command"
	// PartOutput is what a tool or a command printed.
	PartOutput = "output"
	// PartReasoning is the agent's own thinking.
	PartReasoning = "reasoning"
)

// MinScore is the weakest match still shown. A hit below it is noise: it
// matched one word of several, deep inside text nobody reads twice.
const MinScore = 0.25

// snippetWidth is how much of a part one hit shows, in runes. It is wide
// enough for a dialog row and short enough to scan.
const snippetWidth = 120

// PartLabel returns the short name of a part. The terminal, the TUI and Star
// Desktop print this exact string, so a hit does not read differently in each.
func PartLabel(part string) string {
	switch part {
	case PartTitle:
		return "title"
	case PartMessage:
		return "your message"
	case PartAnswer:
		return "agent answer"
	case PartCommand:
		return "command"
	case PartOutput:
		return "tool output"
	case PartReasoning:
		return "thinking"
	}
	return "message"
}

// fieldWeight says what a match in each part is worth. The user's own words
// count most; a title names the session; text deep in tool output counts
// least, because every session is full of it.
func fieldWeight(part string) float64 {
	switch part {
	case PartTitle:
		return 1.5
	case PartMessage:
		return 1.25
	case PartAnswer:
		return 1.0
	case PartCommand:
		return 0.9
	case PartOutput:
		return 0.6
	case PartReasoning:
		return 0.5
	}
	return 0.8
}

// Candidate is one possible hit: a session title, or one indexed part of one
// message. Ranking turns a candidate into a [Result] or drops it.
type Candidate struct {
	SessionID    string
	SessionTitle string
	MessageID    string
	Role         string
	Part         string
	Project      string
	Text         string
	Time         int64
}

// Rank scores every candidate against the query, drops the weak ones,
// collapses duplicate rows and sorts the rest best first.
//
// The order is what makes the list useful: an exact phrase beats every word
// matched, which beats some of the words matched; the same words count more in
// the user's own message than in a tool's output; and a recent hit wins a tie
// against an old one with the same score.
func Rank(q Query, candidates []Candidate, now time.Time) []Result {
	results := make([]Result, 0, len(candidates))
	for _, c := range candidates {
		r, ok := rankCandidate(q, c, now)
		if ok {
			results = append(results, r)
		}
	}
	slices.SortStableFunc(results, compareResults)
	return collapseDuplicates(results)
}

// rankCandidate scores one candidate. It reports false when the candidate is
// too weak to show.
func rankCandidate(q Query, c Candidate, now time.Time) (Result, bool) {
	text := sanitizeText(c.Text)
	if text == "" || len(q.Terms) == 0 {
		return Result{}, false
	}
	words := wordsOf(text)
	coverage, allExact := coverageOf(words, q.Terms)
	phrase := len(q.Words) > 1 && containsWords(words, q.Words)
	if coverage == 0 && !phrase {
		return Result{}, false
	}
	// A hit must match at least half the words. With three words and more
	// that means two of them, which is what "some of the words" is: one
	// word of three is a passing mention, not a match, and it is what turns
	// a search into a wall of near-nonsense. A two-word query keeps a hit
	// with one word, because the other may still be half-typed.
	if len(q.Terms) >= 3 && coverage < 0.5 {
		return Result{}, false
	}

	dilution := lengthDilution(len([]rune(text)))
	score := (0.55*coverage + 0.45*boolScore(phrase)) * fieldWeight(c.Part) * dilution
	// All the words found is worth more than half of them found, so a full
	// match in a long tool output can still beat a partial one in a message.
	score *= 1 + 0.5*coverage
	if allExact {
		score *= 1.05
	}
	score += recencyBonus(now.Unix(), c.Time) * min(1, coverage)
	if score < MinScore {
		return Result{}, false
	}

	kind := KindMessage
	if c.Part == PartTitle {
		kind = KindSession
	}
	result := Result{
		SessionID:    c.SessionID,
		SessionTitle: c.SessionTitle,
		MessageID:    c.MessageID,
		Role:         c.Role,
		Kind:         kind,
		Part:         c.Part,
		PartLabel:    PartLabel(c.Part),
		Source:       SourceLocal,
		Project:      c.Project,
		Snippet:      buildSnippet(text, q),
		Rank:         math.Round(score*1000) / 1000,
		Time:         c.Time,
	}
	return result, true
}

// coverageOf reports what share of the query's words the text matches, and
// whether every one of them matched exactly.
func coverageOf(words, terms []string) (float64, bool) {
	if len(terms) == 0 {
		return 0, false
	}
	total := 0.0
	allExact := true
	for _, term := range terms {
		best := 0.0
		for _, word := range words {
			if s := wordStrength(word, term); s > best {
				best = s
				if best == 1 {
					break
				}
			}
		}
		total += best
		if best < 1 {
			allExact = false
		}
	}
	return total / float64(len(terms)), allExact
}

// wordStrength scores how well one indexed word matches one query word.
//
// An exact word is best. A word that starts with the query word is the user
// still typing, which must count: the list has to narrow while the word is
// incomplete. A word that the query word starts, or that shares a long enough
// beginning, covers plurals and a typo near the end. The weakest tier covers a
// typo elsewhere, and it is deliberately weak: a fuzzy match must never beat a
// real one, and it is dropped outside the user's own words.
func wordStrength(word, term string) float64 {
	if word == term {
		return 1
	}
	if len(term) >= 3 && strings.HasPrefix(word, term) {
		return 0.85
	}
	if isWordForm(term, word) {
		return 0.8
	}
	// Same stem, a plural or a small typo: the words must share their
	// beginning and differ in at most two letters. "migration" and
	// "migrating" do; "checkout" and "checklist" share five letters but are
	// different words, so they do not.
	if len(term) >= 5 && len(word) >= 5 {
		if sharedPrefix(word, term) >= 5 && abs(len(word)-len(term)) <= 3 && withinEdits(word, term, 2) {
			return 0.7
		}
	}
	if len(term) >= 4 && len(word) >= 4 && oneEditApart(word, term) {
		return 0.6
	}
	return 0
}

// isWordForm reports whether term is word with a common ending, which is the
// same word in another form: "migrations" for "migration", "deployed" for
// "deploy". A longer word that merely starts the same way is not: "checkout"
// is not a form of "check".
func isWordForm(term, word string) bool {
	if len(word) < 4 || !strings.HasPrefix(term, word) {
		return false
	}
	switch term[len(word):] {
	case "s", "es", "d", "ed", "ing", "ion", "ions", "ment", "ments", "er", "ers", "ly", "al":
		return true
	}
	return false
}

// lengthDilution discounts long parts: a word buried in sixty thousand
// characters of tool output is a weaker hit than the same word in a sentence.
// It is mild on purpose, so a genuine full match still shows.
func lengthDilution(runes int) float64 {
	if runes <= 600 {
		return 1
	}
	return 1 / (1 + 0.25*math.Log10(1+float64(runes)/600))
}

// recencyBonus is the tie-break between equally good matches. It is small
// enough never to lift a weak hit above a strong one.
func recencyBonus(now, at int64) float64 {
	if at <= 0 || now <= 0 {
		return 0
	}
	ageDays := float64(now-at) / (24 * 60 * 60)
	if ageDays < 0 {
		ageDays = 0
	}
	return 0.15 / (1 + ageDays/45)
}

// compareResults orders hits best first, then newest, then by session so the
// order is stable across identical scores.
func compareResults(a, b Result) int {
	switch {
	case a.Rank > b.Rank:
		return -1
	case a.Rank < b.Rank:
		return 1
	case a.Time > b.Time:
		return -1
	case a.Time < b.Time:
		return 1
	case a.SessionID != b.SessionID:
		return strings.Compare(a.SessionID, b.SessionID)
	case a.MessageID != b.MessageID:
		return strings.Compare(a.MessageID, b.MessageID)
	}
	return strings.Compare(a.Part, b.Part)
}

// PlainSnippet drops the `{{` `}}` match markers, for output that shows the
// words without styling them.
func PlainSnippet(snippet string) string {
	snippet = strings.ReplaceAll(snippet, "{{", "")
	snippet = strings.ReplaceAll(snippet, "}}", "")
	return strings.Join(strings.Fields(snippet), " ")
}

// collapseDuplicates keeps one row per distinct title and excerpt. Forks,
// retries and repeated tool output index the same text many times, and dozens
// of rows reading the same are useless to pick from.
func collapseDuplicates(results []Result) []Result {
	out := make([]Result, 0, len(results))
	seen := make(map[string]struct{}, len(results))
	for _, r := range results {
		key := sanitizeText(r.SessionTitle) + "\x00" + sanitizeText(PlainSnippet(r.Snippet))
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, r)
	}
	return out
}

// CollapseTitles drops a session's title hit when another hit from the same
// session is in the list. The row already carries the session's title, so the
// title row would only say the same thing twice. A session whose title matched
// but whose text did not keeps its title row: that row is the whole point.
func CollapseTitles(results []Result) []Result {
	hasBody := make(map[string]bool, len(results))
	for _, r := range results {
		if r.Part != PartTitle {
			hasBody[r.SessionID] = true
		}
	}
	out := make([]Result, 0, len(results))
	for _, r := range results {
		if r.Part == PartTitle && hasBody[r.SessionID] {
			continue
		}
		out = append(out, r)
	}
	return out
}

// CapTitles keeps at most maxTitles session-title hits, so a common word in
// many titles cannot crowd out the messages the search exists to find. The
// kept titles are the best ranked ones. A list with no message hits keeps its
// first title even when maxTitles is zero.
func CapTitles(results []Result, maxTitles int) []Result {
	if maxTitles < 0 {
		maxTitles = 0
	}
	out := make([]Result, 0, len(results))
	titles := 0
	messages := 0
	for _, r := range results {
		if r.Part == PartTitle {
			if titles >= maxTitles {
				continue
			}
			titles++
		} else {
			messages++
		}
		out = append(out, r)
	}
	if messages == 0 && len(results) > 0 && len(out) == 0 {
		out = append(out, results[0])
	}
	return out
}

// buildSnippet shows one line of the part around the best match, with the
// words that matched wrapped in `{{` and `}}`. It is enough to decide "that's
// the one" without opening the session.
func buildSnippet(text string, q Query) string {
	runes := []rune(text)
	spans := spansOf(runes)
	if len(spans) == 0 {
		return truncateRunes(text, snippetWidth)
	}

	anchor := -1
	if len(q.Words) > 1 {
		if i, ok := findPhrase(spans, runes, q.Words); ok {
			anchor = i
		}
	}
	if anchor < 0 {
		best := 0.0
		for i, span := range spans {
			word := strings.ToLower(string(runes[span.start:span.end]))
			strength := 0.0
			for _, term := range q.Terms {
				strength = max(strength, wordStrength(word, term))
			}
			if strength > best {
				best = strength
				anchor = i
			}
			if best == 1 {
				break
			}
		}
	}
	if anchor < 0 {
		return truncateRunes(text, snippetWidth)
	}

	start := max(0, spans[anchor].start-40)
	for _, span := range spans {
		if span.start >= start {
			start = span.start
			break
		}
	}
	end := min(len(runes), start+snippetWidth)
	// Do not cut a word in half at the end of the window.
	for end < len(runes) && end > start && isWordRune(runes[end]) {
		end--
	}

	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	last := start
	for _, span := range spans {
		if span.start < start || span.end > end {
			continue
		}
		b.WriteString(string(runes[last:span.start]))
		word := string(runes[span.start:span.end])
		if q.matchesWord(word) {
			b.WriteString("{{")
			b.WriteString(word)
			b.WriteString("}}")
		} else {
			b.WriteString(word)
		}
		last = span.end
	}
	b.WriteString(string(runes[last:end]))
	if end < len(runes) {
		b.WriteString("…")
	}
	return b.String()
}

// matchesWord reports whether a word in a snippet is one the query found, so
// the same tiers that scored the hit also highlight it.
func (q Query) matchesWord(word string) bool {
	lower := strings.ToLower(word)
	for _, term := range q.Terms {
		if wordStrength(lower, term) > 0 {
			return true
		}
	}
	return false
}

// span is a word's position inside a rune slice.
type span struct{ start, end int }

// spansOf finds every word in text.
func spansOf(runes []rune) []span {
	var spans []span
	start := -1
	for i, r := range runes {
		if isWordRune(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			spans = append(spans, span{start, i})
			start = -1
		}
	}
	if start >= 0 {
		spans = append(spans, span{start, len(runes)})
	}
	return spans
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_'
}

// findPhrase reports the word index where phraseWords first appear together.
func findPhrase(spans []span, runes []rune, phraseWords []string) (int, bool) {
	if len(phraseWords) == 0 {
		return 0, false
	}
	for i := 0; i+len(phraseWords) <= len(spans); i++ {
		matched := true
		for j, want := range phraseWords {
			word := strings.ToLower(string(runes[spans[i+j].start:spans[i+j].end]))
			if word != want {
				matched = false
				break
			}
		}
		if matched {
			return i, true
		}
	}
	return 0, false
}

// containsWords reports whether words contains phrase exactly, in order.
func containsWords(words, phrase []string) bool {
	if len(phrase) == 0 || len(phrase) > len(words) {
		return false
	}
	for i := 0; i+len(phrase) <= len(words); i++ {
		if slices.Equal(words[i:i+len(phrase)], phrase) {
			return true
		}
	}
	return false
}

// sharedPrefix is the number of leading bytes two words share. Words that
// differ early do not reach the stem tier no matter how long they are.
func sharedPrefix(a, b string) int {
	n := min(len(a), len(b))
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

// withinEdits reports whether a and b differ in at most max insertions,
// deletions or substitutions.
func withinEdits(a, b string, max int) bool {
	if abs(len(a)-len(b)) > max {
		return false
	}
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		best := cur[0]
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			best = min(best, cur[j])
		}
		if best > max {
			return false
		}
		prev, cur = cur, prev
	}
	return prev[len(b)] <= max
}

// oneEditApart reports whether a is one insertion, deletion, substitution or
// adjacent swap away from b.
func oneEditApart(a, b string) bool {
	if abs(len(a)-len(b)) > 1 {
		return false
	}
	if a == b {
		return true
	}
	if len(a) == len(b) {
		i := 0
		for i < len(a) && a[i] == b[i] {
			i++
		}
		if i == len(a) {
			return true
		}
		// One substitution: everything after the first difference agrees.
		if a[i+1:] == b[i+1:] {
			return true
		}
		// One adjacent swap, the most common typo.
		return i+1 < len(a) && a[i] == b[i+1] && a[i+1] == b[i] && a[i+2:] == b[i+2:]
	}
	short, long := a, b
	if len(short) > len(long) {
		short, long = long, short
	}
	i := 0
	for i < len(short) && short[i] == long[i] {
		i++
	}
	return short[i:] == long[i+1:]
}

// sanitizeText makes indexed text safe for one line: no control characters,
// no terminal escapes from tool output, and no runs of spaces.
func sanitizeText(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	space := false
	for _, r := range text {
		if r == 0x1b {
			// Skip a whole ANSI escape, up to its final byte.
			continue
		}
		if !unicode.IsPrint(r) || r == '\uFEFF' {
			if !space {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		if r == ' ' || r == '\u00a0' {
			if !space {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		b.WriteRune(r)
		space = false
	}
	return strings.TrimSpace(b.String())
}

// truncateRunes cuts text to n runes and marks the cut.
func truncateRunes(text string, n int) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= n {
		return string(runes)
	}
	return string(runes[:n]) + "…"
}

func boolScore(v bool) float64 {
	if v {
		return 1
	}
	return 0
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
