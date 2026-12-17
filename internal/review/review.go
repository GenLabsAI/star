// Package review turns a working-tree change into live, actionable findings.
//
// The reviewer is a real agent: it reads the changed files and their
// callers, then prints one REVIEW_FINDING line per problem as soon as it
// confirms it. The UI parses those lines while the agent is still working,
// so findings appear in the pane in real time. The agent ends the run with
// REVIEW_DONE, which is the explicit stop signal.
//
// The package owns no UI and no agent. It builds the brief, parses lines,
// and renders the task that sends chosen findings back to the coder.
package review

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Kind selects what a review looks for.
type Kind string

const (
	// Changes reviews a working-tree change for correctness.
	Changes Kind = "changes"
	// Security reviews the same change for security problems.
	Security Kind = "security"
)

// Valid reports whether k is a review the package knows how to brief.
func (k Kind) Valid() bool { return k == Changes || k == Security }

// String returns the kind as it appears on the wire and in the palette.
func (k Kind) String() string { return string(k) }

// Title is the human name of a kind, for the palette and the pane.
func (k Kind) Title() string {
	if k == Security {
		return "Security Review"
	}
	return "Code Review"
}

// Command returns the slash command that starts this review.
func (k Kind) Command() string {
	if k == Security {
		return "/security-review"
	}
	return "/review"
}

// ParseCommand maps an exact composer entry to a review kind.
func ParseCommand(text string) (Kind, bool) {
	switch strings.TrimSpace(text) {
	case "/review":
		return Changes, true
	case "/security-review":
		return Security, true
	default:
		return "", false
	}
}

// Severity ranks a finding. The order is deliberate: worse sorts first.
type Severity string

const (
	Blocker Severity = "blocker"
	Major   Severity = "major"
	Minor   Severity = "minor"
	Nit     Severity = "nit"
)

// ParseSeverity maps model output onto a known severity, defaulting to
// minor. An unknown word is not worth dropping a real finding over.
func ParseSeverity(s string) Severity {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case string(Blocker), "critical", "high":
		return Blocker
	case string(Major), "medium", "important":
		return Major
	case string(Nit), "low", "trivial":
		return Nit
	default:
		return Minor
	}
}

// Rank orders severities, worst first.
func (s Severity) Rank() int {
	switch s {
	case Blocker:
		return 0
	case Major:
		return 1
	case Minor:
		return 2
	default:
		return 3
	}
}

// Finding is one problem a review raised.
type Finding struct {
	// ID is stable across runs: it is derived from File and Title only, so
	// a finding survives a line move or a reworded detail.
	ID string `json:"id,omitempty"`
	// Severity is the finding's rank.
	Severity Severity `json:"severity"`
	// Title is the one-line summary, and the other half of the identity.
	Title string `json:"title"`
	// File is relative to the repository root.
	File string `json:"file,omitempty"`
	// Line is the line in the new file, zero when the model could not
	// place it.
	Line int `json:"line,omitempty"`
	// Detail explains the problem and when it happens.
	Detail string `json:"detail,omitempty"`
	// Suggestion is the smallest fix, when the agent offered one.
	Suggestion string `json:"suggestion,omitempty"`
}

// Location renders the finding's file and line, or an empty string when
// the agent did not name a file.
func (f Finding) Location() string {
	if f.File == "" {
		return ""
	}
	if f.Line > 0 {
		return fmt.Sprintf("%s:%d", f.File, f.Line)
	}
	return f.File
}

// Live output protocol. The agent prints one FindingPrefix line for each
// finding as it confirms it, then one DoneMarker line.
const (
	FindingPrefix = "REVIEW_FINDING"
	DoneMarker    = "REVIEW_DONE"
)

// ParseFindings extracts every complete REVIEW_FINDING line from text.
// Partial JSON on the last line is ignored: the next streamed chunk will
// complete it. Duplicate IDs are dropped, keeping the first arrival.
func ParseFindings(text string) []Finding {
	var out []Finding
	seen := make(map[string]bool)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, FindingPrefix) {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, FindingPrefix))
		payload = strings.TrimPrefix(payload, ":")
		payload = strings.TrimSpace(payload)
		if payload == "" {
			continue
		}
		var f Finding
		if err := json.Unmarshal([]byte(payload), &f); err != nil {
			continue
		}
		f = normalize(f)
		if f.ID == "" || seen[f.ID] {
			continue
		}
		seen[f.ID] = true
		out = append(out, f)
	}
	return out
}

// Done reports whether text contains the agent's explicit stop signal.
func Done(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		s := strings.TrimSpace(line)
		s = strings.Trim(s, "*_`#> ")
		s = strings.TrimSuffix(s, ".")
		if s == DoneMarker {
			return true
		}
	}
	return false
}

// ParseFinal is the tolerant fallback for a reviewer that ignored the live
// protocol and wrote a fenced findings block at the end instead. The live
// path is preferred; this only stops a valid review becoming "no findings".
func ParseFinal(text string) []Finding {
	payload := lastJSONBlock(text)
	if payload == "" {
		trimmed := strings.TrimSpace(text)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			payload = trimmed
		}
	}
	if payload == "" {
		return nil
	}
	var findings []Finding
	if strings.HasPrefix(strings.TrimSpace(payload), "[") {
		if err := json.Unmarshal([]byte(payload), &findings); err != nil {
			return nil
		}
	} else {
		var envelope struct {
			Findings []Finding `json:"findings"`
		}
		if err := json.Unmarshal([]byte(payload), &envelope); err != nil {
			return nil
		}
		findings = envelope.Findings
	}
	return normalizeAll(findings)
}

// lastJSONBlock returns the body of the last ```json fenced block.
func lastJSONBlock(text string) string {
	const fence = "```json"
	idx := strings.LastIndex(text, fence)
	if idx < 0 {
		return ""
	}
	rest := text[idx+len(fence):]
	end := strings.Index(rest, "```")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

func normalizeAll(in []Finding) []Finding {
	out := make([]Finding, 0, len(in))
	for _, f := range in {
		f = normalize(f)
		if f.ID == "" {
			continue
		}
		out = append(out, f)
	}
	return out
}

// normalize cleans a finding and stamps its stable identity.
func normalize(f Finding) Finding {
	f.Title = strings.TrimSpace(f.Title)
	if f.Title == "" {
		return Finding{}
	}
	f.File = cleanFile(f.File)
	if f.Line < 0 {
		f.Line = 0
	}
	f.Severity = ParseSeverity(string(f.Severity))
	f.Detail = strings.TrimSpace(f.Detail)
	f.Suggestion = strings.TrimSpace(f.Suggestion)
	f.ID = FindingID(f.File, f.Title)
	return f
}

// cleanFile makes a model's path comparable: forward slashes, no leading
// "./", no repository prefix.
func cleanFile(file string) string {
	file = strings.TrimSpace(strings.ReplaceAll(file, "\\", "/"))
	file = strings.TrimPrefix(file, "./")
	return file
}

// FindingID is the stable identity of a finding.
func FindingID(file, title string) string {
	key := cleanFile(file) + "\x00" + normalizeTitle(title)
	sum := sha256.Sum256([]byte(key))
	return "rv-" + hex.EncodeToString(sum[:])[:10]
}

// normalizeTitle folds case, spacing and trailing punctuation so the same
// title typed slightly differently still matches.
func normalizeTitle(title string) string {
	title = strings.ToLower(strings.Join(strings.Fields(title), " "))
	return strings.TrimRight(title, " .:;!?")
}

// Sort orders findings worst first, then by file and line.
func Sort(findings []Finding) {
	sort.SliceStable(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if a.Severity.Rank() != b.Severity.Rank() {
			return a.Severity.Rank() < b.Severity.Rank()
		}
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.ID < b.ID
	})
}

// Summary is a one-line description of a set of findings.
func Summary(findings []Finding) string {
	if len(findings) == 0 {
		return "Review complete: no findings"
	}
	blockers := 0
	for _, f := range findings {
		if f.Severity == Blocker {
			blockers++
		}
	}
	switch {
	case blockers > 0:
		return fmt.Sprintf("%d findings, %d blocker", len(findings), blockers)
	case len(findings) == 1:
		return "1 finding"
	default:
		return fmt.Sprintf("%d findings", len(findings))
	}
}

// FixTask is the prompt that sends exactly the chosen findings to the coder.
// It names every finding in full so the coder does not need the review's
// context, and says plainly that untouched findings stay untouched.
func FixTask(findings []Finding) string {
	var b strings.Builder
	if len(findings) == 1 {
		b.WriteString("Fix only this code review finding. Leave every other problem in the tree alone.\n\n")
	} else {
		fmt.Fprintf(&b, "Fix only these %d code review findings. Leave every other problem in the tree alone.\n\n", len(findings))
	}
	for i, f := range findings {
		loc := f.Location()
		if loc == "" {
			loc = "location not reported"
		}
		fmt.Fprintf(&b, "%d. [%s] %s — %s\n", i+1, strings.ToUpper(string(f.Severity)), f.Title, loc)
		if f.Detail != "" {
			fmt.Fprintf(&b, "   Problem: %s\n", oneLine(f.Detail))
		}
		if f.Suggestion != "" {
			fmt.Fprintf(&b, "   Suggested fix: %s\n", oneLine(f.Suggestion))
		}
	}
	b.WriteString("\nDo not start a new review. Do not change code outside these findings. When done, reply with the files you changed and nothing else.")
	return b.String()
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// TooLargeError reports a change larger than the review will send.
type TooLargeError struct {
	// Size is the size of the collected diff in bytes.
	Size int
	// Limit is the maximum diff this build sends.
	Limit int
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf(
		"the change is %s, over the %s review limit; nothing was sent. Review a narrower change, such as a single path.",
		humanBytes(e.Size), humanBytes(e.Limit),
	)
}

func humanBytes(n int) string {
	switch {
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.0f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
