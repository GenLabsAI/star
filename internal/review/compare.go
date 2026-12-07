package review

import (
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

// Compare matches two finding lists by key.
func Compare(previous, current []Finding) Comparison {
	before := make(map[string]Finding, len(previous))
	for _, f := range previous {
		before[f.Key()] = f
	}
	after := make(map[string]bool, len(current))
	cmp := Comparison{}
	for _, f := range current {
		key := f.Key()
		after[key] = true
		if _, ok := before[key]; ok {
			cmp.Remaining = append(cmp.Remaining, f)
			continue
		}
		cmp.New = append(cmp.New, f)
	}
	for _, f := range previous {
		if !after[f.Key()] {
			cmp.Resolved = append(cmp.Resolved, f)
		}
	}
	return cmp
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
