package review

import "strings"

// SameDefect reports whether two findings describe the same problem. The file
// must agree. A model rewords findings between runs and re-grades them, so
// exact title matching is not enough: shared vocabulary plus a nearby line is
// evidence of one defect, while severity only adds confidence.
func SameDefect(a, b Finding) bool {
	_, ok := matchScore(a, b)
	return ok
}

// matchScore reports whether two findings describe the same defect, and how
// strongly. The file must agree. Severity only adds confidence: a model that
// re-grades the same defect is still reporting one finding, not resolving it
// and inventing another.
func matchScore(a, b Finding) (float64, bool) {
	if cleanFile(a.File) != cleanFile(b.File) {
		return 0, false
	}

	ta, tb := tokens(defectText(a)), tokens(defectText(b))
	similarity := jaccard(ta, tb)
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
	containment := sharedRatio(ta, tb)
	if similarity < 0.30 && !(near && containment >= 0.35) {
		return 0, false
	}
	score := 0.7*similarity + 0.3*containment
	if a.Severity == b.Severity {
		score += 0.1
	}
	return score, true
}

// defectText combines a finding's one-line title and its detail, so a reworded
// detail still contributes to the vocabulary match.
func defectText(f Finding) string {
	if f.Detail == "" {
		return f.Title
	}
	return f.Title + " " + f.Detail
}

// tokens lowercases text and splits it into meaningful words.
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
