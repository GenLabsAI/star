package review

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	// MaxFindings caps what one review returns. A model that emits more
	// than this is almost certainly padding.
	MaxFindings = 100
	// maxMessageLen keeps a finding one readable line.
	maxMessageLen = 300
	// maxFixLen keeps a suggested fix from swallowing the dialog.
	maxFixLen = 800
)

// Parse validates a model reply into findings.
//
// It accepts a bare JSON array or an object with a "findings" key, tolerates
// a code fence or a sentence around the JSON, and rejects anything else. A
// reply with any invalid finding is an error as a whole: half-checked
// findings in the UI would be worse than asking the user to run it again.
func Parse(raw string) ([]Finding, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return nil, fmt.Errorf("%w: the model returned an empty reply", ErrUnparseable)
	}

	if block := fencedBlock(text); block != "" {
		text = block
	}

	var payload struct {
		Findings []jsonFinding `json:"findings"`
	}
	object, isObject := extractJSONObject(text)
	if isObject && !strings.HasPrefix(text, "[") {
		if err := json.Unmarshal([]byte(object), &payload); err != nil {
			if looksLikeRefusal(text) {
				return nil, ErrRefused
			}
			return nil, fmt.Errorf("%w: %v", ErrUnparseable, err)
		}
	} else {
		array, isArray := extractJSONArray(text)
		if !isArray {
			if looksLikeRefusal(text) {
				return nil, ErrRefused
			}
			return nil, fmt.Errorf("%w: no JSON object or array in the reply", ErrUnparseable)
		}
		if err := json.Unmarshal([]byte(array), &payload.Findings); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrUnparseable, err)
		}
	}

	findings := make([]Finding, 0, len(payload.Findings))
	seen := make(map[string]bool, len(payload.Findings))
	for i, rawFinding := range payload.Findings {
		finding, err := rawFinding.validate()
		if err != nil {
			return nil, fmt.Errorf("%w: finding %d: %v", ErrUnparseable, i+1, err)
		}
		if seen[finding.Key()] {
			continue
		}
		seen[finding.Key()] = true
		findings = append(findings, finding)
	}
	return findings, nil
}

// jsonFinding is the wire shape, kept loose so validation can explain what is
// wrong instead of unmarshalling into a zero value.
type jsonFinding struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
	Fix      string `json:"fix"`
}

func (j jsonFinding) validate() (Finding, error) {
	file := normalizeFile(j.File)
	if file == "" {
		return Finding{}, errors.New("missing file")
	}
	if strings.HasPrefix(file, "/") || strings.HasPrefix(file, "../") || strings.Contains(file, "/../") {
		return Finding{}, fmt.Errorf("file %q is not repository-relative", j.File)
	}
	if j.Line < 0 {
		return Finding{}, fmt.Errorf("line %d is negative", j.Line)
	}

	severity, err := parseSeverity(j.Severity)
	if err != nil {
		return Finding{}, err
	}

	message := oneLine(j.Message)
	if message == "" {
		return Finding{}, errors.New("missing message")
	}
	if len(message) > maxMessageLen {
		message = message[:maxMessageLen-1] + "…"
	}

	fix := strings.TrimSpace(j.Fix)
	if len(fix) > maxFixLen {
		fix = fix[:maxFixLen-1] + "…"
	}

	return Finding{
		File:     file,
		Line:     j.Line,
		Severity: severity,
		Message:  message,
		Fix:      fix,
	}, nil
}

// parseSeverity accepts the documented names plus the obvious synonyms a
// model reaches for, and rejects everything else.
func parseSeverity(raw string) (Severity, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "error", "critical", "bug":
		return SeverityError, nil
	case "warning", "warn":
		return SeverityWarning, nil
	case "note", "info", "nit", "hint":
		return SeverityNote, nil
	case "":
		return "", errors.New("missing severity")
	default:
		return "", fmt.Errorf("unknown severity %q (want error, warning or note)", raw)
	}
}

// normalizeFile turns a diff header path into a repository-relative one.
func normalizeFile(file string) string {
	file = strings.TrimSpace(file)
	file = strings.ReplaceAll(file, "\\", "/")
	file = strings.TrimPrefix(file, "./")
	return file
}

// normalizeMessage collapses whitespace and drops trailing punctuation so
// the same finding worded slightly differently still keys the same.
func normalizeMessage(message string) string {
	message = strings.ToLower(oneLine(message))
	return strings.TrimRight(message, ".!;: ")
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// fencedBlock returns the body of the first ``` fence, if any.
func fencedBlock(text string) string {
	start := strings.Index(text, "```")
	if start < 0 {
		return ""
	}
	rest := text[start+3:]
	if nl := strings.IndexByte(rest, '\n'); nl >= 0 && !strings.Contains(rest[:nl], "}") {
		rest = rest[nl+1:]
	}
	rest = strings.TrimPrefix(strings.TrimSpace(rest), "json")
	end := strings.Index(rest, "```")
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(rest[:end])
}

// extractJSONObject returns the outermost {...} in text.
func extractJSONObject(text string) (string, bool) {
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return "", false
	}
	return text[start : end+1], true
}

// extractJSONArray returns the outermost [...] in text.
func extractJSONArray(text string) (string, bool) {
	start := strings.Index(text, "[")
	end := strings.LastIndex(text, "]")
	if start < 0 || end <= start {
		return "", false
	}
	return text[start : end+1], true
}

// refusalPhrases are how a provider or model declines in prose. A reply
// containing one and no findings is reported as a refusal, not as a parse
// bug, because the user's fix is different: rephrase or switch models.
var refusalPhrases = []string{
	"i can't help with",
	"i cannot help with",
	"i can't assist",
	"i cannot assist",
	"i'm unable to",
	"i am unable to",
	"i won't",
	"i will not",
	"cannot review this",
	"can't review this",
}

func looksLikeRefusal(text string) bool {
	lower := strings.ToLower(text)
	for _, phrase := range refusalPhrases {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}
