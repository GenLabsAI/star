package review

import (
	"strings"
	"sync"
)

// Comparison is the diff between the previous review of a target and the
// one just finished. Findings are matched by Key, not by line, so a fix that
// shifts code does not turn every remaining finding into a new one.
type Comparison struct {
	// Previous is the review this one is compared with. Nil when there was
	// no earlier review, in which case New holds every finding.
	Previous *Result
	// Resolved were reported before and are gone now.
	Resolved []Finding
	// New is reported now and was not reported before.
	New []Finding
	// Remaining appears in both.
	Remaining []Finding
}

// HasChanges reports whether the rerun changed anything.
func (c Comparison) HasChanges() bool {
	return len(c.Resolved) > 0 || len(c.New) > 0
}

// Summary renders the diff in one line.
func (c Comparison) Summary() string {
	if c.Previous == nil && len(c.Resolved) == 0 {
		if len(c.New) == 0 {
			return "No findings"
		}
		return plural(len(c.New), "finding") + " found"
	}
	return itoa(len(c.Resolved)) + " resolved · " +
		itoa(len(c.New)) + " new · " +
		itoa(len(c.Remaining)) + " remaining"
}

// Compare matches two finding lists. A finding is the same when it is on the
// same file with the same severity and either sits within a few lines or is
// worded similarly. Exact message matching is not enough: the model rewords
// the same defect between runs, and every rewording being "new" would make
// the rerun useless. Greedy best-match keeps a moved finding remaining and a
// fixed one resolved.
func Compare(previous, current []Finding) Comparison {
	used := make([]bool, len(previous))
	cmp := Comparison{}
	for _, f := range current {
		best, bestScore := -1, -1.0
		for i, p := range previous {
			if used[i] {
				continue
			}
			score, ok := matchScore(p, f)
			if ok && score > bestScore {
				best, bestScore = i, score
			}
		}
		if best >= 0 {
			used[best] = true
			cmp.Remaining = append(cmp.Remaining, f)
			continue
		}
		cmp.New = append(cmp.New, f)
	}
	for i, f := range previous {
		if !used[i] {
			cmp.Resolved = append(cmp.Resolved, f)
		}
	}
	return cmp
}

// matchScore reports whether two findings describe the same defect, and how
// strongly. The file must agree. Severity only adds confidence: a model that
// re-grades the same defect (warning on the first pass, error on the second)
// is still reporting one finding, not resolving it and inventing another.
func matchScore(a, b Finding) (float64, bool) {
	if a.File != b.File {
		return 0, false
	}

	similarity := jaccard(tokens(a.Message), tokens(b.Message))
	near := false
	if a.Line > 0 && b.Line > 0 {
		delta := a.Line - b.Line
		if delta < 0 {
			delta = -delta
		}
		near = delta <= 5
	}
	// A line on its own is not evidence: two different defects can sit a few
	// lines apart. A shared vocabulary is the evidence; nearness weakens the
	// bar because the model's rewording is less drastic for the same spot.
	// Containment (not just Jaccard) so a terse message is not punished for
	// the model's new verbosity.
	containment := sharedRatio(tokens(a.Message), tokens(b.Message))
	if similarity < 0.30 && !(near && containment >= 0.35) {
		return 0, false
	}
	score := 0.7*similarity + 0.3*containment
	if a.Severity == b.Severity {
		score += 0.1
	}
	return score, true
}

// tokens lowercases a message and splits it into meaningful words.
func tokens(message string) map[string]bool {
	set := make(map[string]bool)
	for _, word := range strings.FieldsFunc(strings.ToLower(message), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}) {
		if len(word) < 3 || stopWords[word] {
			continue
		}
		set[word] = true
	}
	return set
}

// sharedRatio is how much of the shorter message's vocabulary appears in the
// longer one.
func sharedRatio(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	shared := 0
	for word := range a {
		if b[word] {
			shared++
		}
	}
	return float64(shared) / float64(min(len(a), len(b)))
}

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	shared := 0
	for word := range a {
		if b[word] {
			shared++
		}
	}
	union := len(a) + len(b) - shared
	if union == 0 {
		return 0
	}
	return float64(shared) / float64(union)
}

// stopWords are the glue words that say nothing about which defect this is.
var stopWords = map[string]bool{
	"the": true, "and": true, "for": true, "that": true, "this": true,
	"with": true, "from": true, "are": true, "was": true, "not": true,
	"has": true, "have": true, "but": true, "its": true, "can": true,
	"when": true, "which": true, "then": true, "than": true, "into": true,
	"out": true, "use": true, "uses": true, "using": true, "code": true,
	"allows": true, "allow": true, "causing": true, "because": true,
	"should": true, "would": true, "could": true, "does": true, "will": true,
}

// History remembers the last review of each target so a rerun can be diffed
// against it. It is safe for concurrent use because the review runs on a
// tea.Cmd goroutine while the UI keeps rendering.
type History struct {
	mu   sync.Mutex
	last map[string]Result
}

// NewHistory creates an empty history.
func NewHistory() *History {
	return &History{last: make(map[string]Result)}
}

// Record stores a completed review and returns how it differs from the
// previous review of the same mode and target. The first run for a target
// returns a Comparison with Previous nil and every finding in New.
func (h *History) Record(result Result) Comparison {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.last == nil {
		h.last = make(map[string]Result)
	}

	key := historyKey(result.Mode, result.Target)
	previous, ok := h.last[key]
	h.last[key] = result

	cmp := Compare(previous.Findings, result.Findings)
	if ok {
		cmp.Previous = &previous
	}
	return cmp
}

// Last returns the stored review for a mode and target.
func (h *History) Last(mode Mode, target Target) (Result, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	result, ok := h.last[historyKey(mode, target)]
	return result, ok
}

// Reset forgets every stored review, used when the session changes.
func (h *History) Reset() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.last = make(map[string]Result)
}

func historyKey(mode Mode, target Target) string {
	return string(mode) + "|" + target.Key()
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return itoa(n) + " " + noun + "s"
}

// itoa is a tiny positive-int formatter to keep the summary allocation-free
// and independent of fmt.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
