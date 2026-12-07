// Package review runs a read-only code review as a one-shot model call and
// returns structured findings.
//
// It never writes to the repository: the source collector only reads git
// state, the prompt is a single request, and the reply is validated before
// anything reaches the UI. A malformed reply is an error, never findings.
package review

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Mode selects which prompt the reviewer uses. The two modes share the
// finding format and differ only in what the model is asked to look for.
type Mode string

const (
	// ModeReview is a general correctness review.
	ModeReview Mode = "review"
	// ModeSecurity is a security-focused review.
	ModeSecurity Mode = "security-review"
)

// Valid reports whether the mode is one the reviewer knows.
func (m Mode) Valid() bool {
	return m == ModeReview || m == ModeSecurity
}

// Title is the human name of the mode.
func (m Mode) Title() string {
	if m == ModeSecurity {
		return "Security Review"
	}
	return "Code Review"
}

// TargetKind is what a review points at.
type TargetKind string

const (
	// TargetUncommitted reviews the working tree's uncommitted changes,
	// staged and unstaged, including untracked files.
	TargetUncommitted TargetKind = "changes"
	// TargetRange reviews a commit range such as main..HEAD.
	TargetRange TargetKind = "range"
	// TargetPath reviews one file or directory as it is on disk.
	TargetPath TargetKind = "path"
)

// Target is the thing under review. The zero value reviews uncommitted
// changes.
type Target struct {
	Kind TargetKind
	// Path is the file or directory for TargetPath.
	Path string
	// Base and Head are the commit range for TargetRange.
	Base string
	Head string
}

// Uncommitted reviews the working tree's uncommitted changes.
func Uncommitted() Target {
	return Target{Kind: TargetUncommitted}
}

// Range reviews base..head.
func Range(base, head string) Target {
	return Target{Kind: TargetRange, Base: base, Head: head}
}

// Path reviews a file or directory on disk.
func Path(path string) Target {
	return Target{Kind: TargetPath, Path: path}
}

// Key is a stable identity for the target, used to pair a re-review with the
// run it is diffed against.
func (t Target) Key() string {
	switch t.Kind {
	case TargetRange:
		return "range:" + t.Base + ".." + t.Head
	case TargetPath:
		return "path:" + t.Path
	default:
		return "changes"
	}
}

// Label is how the target is named in prompts and in the UI.
func (t Target) Label() string {
	switch t.Kind {
	case TargetRange:
		return t.Base + ".." + t.Head
	case TargetPath:
		return t.Path
	default:
		return "uncommitted changes"
	}
}

// Severity ranks a finding. The order is error, warning, note.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
	SeverityNote    Severity = "note"
)

// Rank orders severities for sorting and colour lookup; a lower rank is
// more serious. Unknown severities sort last.
func (s Severity) Rank() int {
	switch s {
	case SeverityError:
		return 0
	case SeverityWarning:
		return 1
	case SeverityNote:
		return 2
	default:
		return 3
	}
}

// Finding is one issue the reviewer reported. It is read-only data: nothing
// in this package acts on a finding, the UI decides what to do with it.
type Finding struct {
	// File is a repository-relative path.
	File string `json:"file"`
	// Line is the 1-based line the finding points at. Zero means the
	// finding is about the file as a whole.
	Line int `json:"line"`
	// Severity is error, warning or note.
	Severity Severity `json:"severity"`
	// Message is one line describing the problem.
	Message string `json:"message"`
	// Fix is the suggested fix, possibly empty.
	Fix string `json:"fix"`
}

// Key identifies a finding across runs. Line numbers move when code is
// edited, so the key deliberately leaves the line out: a finding on the same
// file with the same severity and message is the same finding even if it
// shifted by a few lines. That is what makes "resolved" mean fixed rather
// than "moved".
func (f Finding) Key() string {
	return f.File + "\x00" + string(f.Severity) + "\x00" + normalizeMessage(f.Message)
}

// String renders the finding as file:line for logs and messages.
func (f Finding) String() string {
	if f.Line > 0 {
		return fmt.Sprintf("%s:%d", f.File, f.Line)
	}
	return f.File
}

// Result is one completed review.
type Result struct {
	Mode   Mode     `json:"mode"`
	Target Target   `json:"target"`
	Files  []string `json:"files"`
	Bytes  int      `json:"bytes"`
	// Dropped counts findings that exceeded MaxFindings.
	Dropped int `json:"dropped"`
	// Findings are sorted by severity, then file, then line.
	Findings []Finding `json:"findings"`
}

// Counts returns the number of findings at each severity.
func (r Result) Counts() (errs, warnings, notes int) {
	for _, f := range r.Findings {
		switch f.Severity {
		case SeverityError:
			errs++
		case SeverityWarning:
			warnings++
		case SeverityNote:
			notes++
		}
	}
	return errs, warnings, notes
}

// Summary is a one-line description used for toasts.
func (r Result) Summary() string {
	if len(r.Findings) == 0 {
		return "No findings in " + r.Target.Label()
	}
	return fmt.Sprintf("%d findings in %s", len(r.Findings), r.Target.Label())
}

// Errors returned by the reviewer. Callers can test for them with
// errors.Is to show a specific message rather than a raw error.
var (
	// ErrNoChanges means the target held nothing to review.
	ErrNoChanges = errors.New("nothing to review")
	// ErrUnparseable means the model replied, but not with findings.
	ErrUnparseable = errors.New("the model reply did not parse as findings")
	// ErrRefused means the provider's safety classifier refused the request.
	ErrRefused = errors.New("the model refused the review")
	// ErrUnavailable means no reviewer is wired up in this mode.
	ErrUnavailable = errors.New("code review needs the in-process agent; unset CRUSH_CLIENT_SERVER and retry")
)

// TooLargeError reports a target larger than the reviewer will send.
type TooLargeError struct {
	// Bytes is the size of the collected input.
	Bytes int
	// Limit is the maximum this build sends.
	Limit int
	// Label names the target.
	Label string
}

func (e *TooLargeError) Error() string {
	return fmt.Sprintf(
		"%s is %s, over the %s review limit; nothing was sent. Review a narrower target, such as a single path or a commit range.",
		e.Label, humanBytes(e.Bytes), humanBytes(e.Limit),
	)
}

// CompleteFunc asks a model one question and returns its text. Tests pass a
// fake; the app passes a fantasy one-shot call. Returning ErrRefused marks a
// provider refusal.
type CompleteFunc func(ctx context.Context, system, prompt string) (string, error)

// Reviewer turns a target into validated findings.
type Reviewer struct {
	// Source reads the target. GitSource is the real one.
	Source Source
	// Complete asks the model. Required.
	Complete CompleteFunc
}

// Run reviews one target. It returns ErrNoChanges when there is nothing to
// look at, *TooLargeError when the target exceeds the limit, ErrRefused when
// the model refuses, and ErrUnparseable when the reply is not findings.
func (r *Reviewer) Run(ctx context.Context, req Request) (Result, error) {
	if req.Mode == "" {
		req.Mode = ModeReview
	}
	if !req.Mode.Valid() {
		return Result{}, fmt.Errorf("unknown review mode %q", req.Mode)
	}
	if r.Complete == nil {
		return Result{}, errors.New("review has no model client")
	}
	if r.Source == nil {
		return Result{}, errors.New("review has no source")
	}

	input, err := r.Source.Collect(ctx, req.Target)
	if err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(input.Text) == "" {
		return Result{}, fmt.Errorf("%w: %s", ErrNoChanges, req.Target.Label())
	}

	system := systemPrompt(req.Mode)
	prompt := userPrompt(req.Mode, input)
	raw, err := r.Complete(ctx, system, prompt)
	if err != nil {
		return Result{}, err
	}
	findings, err := Parse(raw)
	if errors.Is(err, ErrUnparseable) {
		// One repair attempt. Models occasionally write a bare word where a
		// JSON value belongs ("line": unknown); re-asking with the parse
		// error usually returns valid findings. A refusal is not retried,
		// and a second failure is reported as-is: the UI still never shows
		// unvalidated findings.
		raw, err = r.Complete(ctx, system, repairPrompt(prompt, err))
		if err != nil {
			return Result{}, err
		}
		findings, err = Parse(raw)
	}
	if err != nil {
		return Result{}, err
	}
	remapFiles(findings, input.Files)

	dropped := 0
	if len(findings) > MaxFindings {
		dropped = len(findings) - MaxFindings
		findings = findings[:MaxFindings]
	}
	sortFindings(findings)

	return Result{
		Mode:     req.Mode,
		Target:   req.Target,
		Files:    input.Files,
		Bytes:    len(input.Text),
		Dropped:  dropped,
		Findings: findings,
	}, nil
}

// sortFindings orders by severity, then file, then line, keeping the model's
// order for ties.
// remapFiles points findings at the files the review actually collected.
// Models copy a diff header's "b/" prefix often enough that rejecting it
// would throw away good findings; matching it back against the real file
// list is unambiguous in that direction, and leaves genuinely unknown paths
// alone so the UI can still show them.
func remapFiles(findings []Finding, files []string) {
	if len(files) == 0 {
		return
	}
	known := make(map[string]bool, len(files))
	for _, file := range files {
		known[file] = true
	}
	for i := range findings {
		file := findings[i].File
		if known[file] {
			continue
		}
		for _, prefix := range []string{"a/", "b/"} {
			if stripped := strings.TrimPrefix(file, prefix); stripped != file && known[stripped] {
				findings[i].File = stripped
				break
			}
		}
	}
}

func sortFindings(findings []Finding) {
	// Stable so an equal ranking keeps the model's order.
	stableSort(findings, func(a, b Finding) bool {
		if ra, rb := a.Severity.Rank(), b.Severity.Rank(); ra != rb {
			return ra < rb
		}
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
}

func stableSort[T any](items []T, less func(a, b T) bool) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && less(items[j], items[j-1]); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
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
