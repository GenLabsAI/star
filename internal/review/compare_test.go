package review

import "testing"

func finding(file string, line int, severity Severity, message string) Finding {
	return Finding{File: file, Line: line, Severity: severity, Message: message}
}

func TestCompareResolvedNewRemaining(t *testing.T) {
	t.Parallel()

	previous := []Finding{
		finding("a.go", 10, SeverityError, "unchecked error"),
		finding("a.go", 22, SeverityWarning, "missing lock"),
		finding("b.go", 3, SeverityNote, "use errors.Is"),
	}
	current := []Finding{
		// Same finding, moved 30 lines by the fix above it.
		finding("a.go", 40, SeverityError, "unchecked error"),
		// New problem introduced by the fix.
		finding("a.go", 41, SeverityWarning, "lock taken twice"),
		// Unchanged.
		finding("b.go", 3, SeverityNote, "use errors.Is"),
	}

	cmp := Compare(previous, current)
	if len(cmp.Resolved) != 1 || cmp.Resolved[0].Message != "missing lock" {
		t.Fatalf("resolved = %+v", cmp.Resolved)
	}
	if len(cmp.New) != 1 || cmp.New[0].Message != "lock taken twice" {
		t.Fatalf("new = %+v", cmp.New)
	}
	if len(cmp.Remaining) != 2 {
		t.Fatalf("remaining = %+v, want 2", cmp.Remaining)
	}
	if !cmp.HasChanges() {
		t.Fatal("HasChanges() = false, want true")
	}
	if got, want := cmp.Summary(), "1 resolved · 1 new · 2 remaining"; got != want {
		t.Fatalf("Summary() = %q, want %q", got, want)
	}
}

func TestCompareMatchesRewordedFinding(t *testing.T) {
	t.Parallel()

	previous := []Finding{
		finding("store.go", 40, SeverityError, "Load discards the error from os.ReadFile"),
	}
	current := []Finding{
		// Same defect, same place, worded differently by the model.
		finding("store.go", 42, SeverityError, "The error returned by os.ReadFile is dropped, so a missing file looks empty"),
	}

	cmp := Compare(previous, current)
	if len(cmp.Remaining) != 1 || len(cmp.New) != 0 || len(cmp.Resolved) != 0 {
		t.Fatalf("comparison = %+v, want the reworded finding remaining", cmp)
	}
}

func TestCompareMatchesRegradedFinding(t *testing.T) {
	t.Parallel()

	previous := []Finding{
		finding("store.go", 17, SeverityWarning, "Store methods access the items map without holding the mutex, causing a data race."),
	}
	current := []Finding{
		// The second pass calls the same defect an error and rewords it.
		finding("store.go", 41, SeverityError, "Data race: Range and Get access shared items map without holding s.mu"),
	}

	cmp := Compare(previous, current)
	if len(cmp.Remaining) != 1 || len(cmp.New) != 0 || len(cmp.Resolved) != 0 {
		t.Fatalf("comparison = %+v, want the re-graded finding remaining", cmp)
	}
}

func TestCompareKeepsNearbyDistinctFindingsSeparate(t *testing.T) {
	t.Parallel()

	previous := []Finding{
		finding("a.go", 5, SeverityWarning, "missing lock"),
	}
	current := []Finding{
		// One line away, same severity, but a different defect and no shared words.
		finding("a.go", 6, SeverityWarning, "logged secret"),
	}

	cmp := Compare(previous, current)
	if len(cmp.New) != 1 || len(cmp.Resolved) != 1 || len(cmp.Remaining) != 0 {
		t.Fatalf("comparison = %+v, want one new and one resolved", cmp)
	}
}

func TestCompareStableOnNoChange(t *testing.T) {
	t.Parallel()

	findings := []Finding{
		finding("a.go", 1, SeverityError, "one"),
		finding("b.go", 2, SeverityWarning, "two"),
	}
	cmp := Compare(findings, findings)
	if len(cmp.Resolved) != 0 || len(cmp.New) != 0 || len(cmp.Remaining) != 2 {
		t.Fatalf("comparison = %+v, want all remaining", cmp)
	}
	if cmp.HasChanges() {
		t.Fatal("HasChanges() = true, want false")
	}
}

func TestHistoryRecordsAndDiffs(t *testing.T) {
	t.Parallel()

	h := NewHistory()
	target := Uncommitted()

	first := Result{Mode: ModeReview, Target: target, Findings: []Finding{
		finding("a.go", 1, SeverityError, "unchecked error"),
		finding("a.go", 5, SeverityWarning, "missing lock"),
	}}
	cmp := h.Record(first)
	if cmp.Previous != nil {
		t.Fatal("first run has a previous review")
	}
	if len(cmp.New) != 2 || len(cmp.Resolved) != 0 {
		t.Fatalf("first comparison = %+v", cmp)
	}

	second := Result{Mode: ModeReview, Target: target, Findings: []Finding{
		finding("a.go", 1, SeverityError, "unchecked error"),
		finding("a.go", 6, SeverityWarning, "logged secret"),
	}}
	cmp = h.Record(second)
	if cmp.Previous == nil {
		t.Fatal("second run has no previous review")
	}
	if len(cmp.Resolved) != 1 || cmp.Resolved[0].Message != "missing lock" {
		t.Fatalf("resolved = %+v", cmp.Resolved)
	}
	if len(cmp.New) != 1 || cmp.New[0].Message != "logged secret" {
		t.Fatalf("new = %+v", cmp.New)
	}
	if len(cmp.Remaining) != 1 {
		t.Fatalf("remaining = %+v", cmp.Remaining)
	}

	// A different mode is a separate history entry.
	other := h.Record(Result{Mode: ModeSecurity, Target: target, Findings: nil})
	if other.Previous != nil {
		t.Fatal("security mode reused the review history")
	}
}

func TestHistoryReset(t *testing.T) {
	t.Parallel()

	h := NewHistory()
	h.Record(Result{Mode: ModeReview, Target: Uncommitted(), Findings: []Finding{
		finding("a.go", 1, SeverityError, "one"),
	}})
	h.Reset()
	if _, ok := h.Last(ModeReview, Uncommitted()); ok {
		t.Fatal("Last() found a review after Reset")
	}
}
