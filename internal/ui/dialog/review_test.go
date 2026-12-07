package dialog

import (
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/review"
	"github.com/charmbracelet/crush/internal/ui/common"
)

func reviewFixture(t *testing.T) (*Review, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n\nfunc A() {}\n\nfunc B() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	previous := []review.Finding{
		{File: "a.go", Line: 3, Severity: review.SeverityWarning, Message: "missing lock"},
	}
	current := review.Result{
		Mode:   review.ModeReview,
		Target: review.Uncommitted(),
		Files:  []string{"a.go"},
		Bytes:  100,
		Findings: []review.Finding{
			{File: "a.go", Line: 3, Severity: review.SeverityError, Message: "unchecked error", Fix: "return err"},
			{File: "a.go", Line: 5, Severity: review.SeverityNote, Message: "name it better"},
		},
	}
	cmp := review.Compare(previous, current.Findings)
	cmp.Previous = &review.Result{Mode: review.ModeReview, Target: review.Uncommitted(), Findings: previous}

	com := common.NewCommon(nil, "")
	return NewReview(com, current, cmp, dir), dir
}

func TestReviewRowsAndSections(t *testing.T) {
	t.Parallel()

	d, _ := reviewFixture(t)
	finding, ok := d.Selected()
	if !ok {
		t.Fatal("no finding selected on open")
	}
	if finding.Message != "unchecked error" {
		t.Fatalf("first selection = %q, want the new finding first", finding.Message)
	}

	var sections []string
	for _, row := range d.rows {
		if row.finding == nil {
			sections = append(sections, row.section)
		}
	}
	want := []string{"NEW", "RESOLVED"}
	if len(sections) != len(want) {
		t.Fatalf("sections = %v, want %v", sections, want)
	}
	for i := range want {
		if sections[i] != want[i] {
			t.Fatalf("sections = %v, want %v", sections, want)
		}
	}
}

func TestReviewNavigationAndActions(t *testing.T) {
	t.Parallel()

	d, _ := reviewFixture(t)
	down := tea.KeyPressMsg{Code: tea.KeyDown}
	d.HandleMsg(down)
	finding, _ := d.Selected()
	if finding.Message != "name it better" {
		t.Fatalf("after down selected %q", finding.Message)
	}

	// The cursor skips the RESOLVED header and lands on the resolved finding.
	d.HandleMsg(down)
	finding, _ = d.Selected()
	if finding.Message != "missing lock" {
		t.Fatalf("after second down selected %q, want the resolved finding", finding.Message)
	}

	// t hands the selected finding to the agent.
	d.HandleMsg(tea.KeyPressMsg{Code: 't', Text: "t"})
	// The action is returned, not stored; ask again through a fresh press
	// on a known selection.
	d2, _ := reviewFixture(t)
	action := d2.HandleMsg(tea.KeyPressMsg{Code: 't', Text: "t"})
	task, ok := action.(ActionReviewTask)
	if !ok {
		t.Fatalf("action = %T, want ActionReviewTask", action)
	}
	if task.Finding.Message != "unchecked error" {
		t.Fatalf("task finding = %q", task.Finding.Message)
	}

	action = d2.HandleMsg(keyPress("r"))
	if _, ok := action.(ActionReviewRerun); !ok {
		t.Fatalf("action = %T, want ActionReviewRerun", action)
	}
}

func TestReviewEnterJumpsOrShowsExcerpt(t *testing.T) {
	d, _ := reviewFixture(t)

	// With an editor configured, Enter asks the UI to open file:line.
	t.Setenv("EDITOR", "vi")
	action := d.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter})
	jump, ok := action.(ActionReviewJump)
	if !ok {
		t.Fatalf("action = %T, want ActionReviewJump", action)
	}
	if jump.File != "a.go" || jump.Line != 3 {
		t.Fatalf("jump = %+v", jump)
	}

	// Without one, Enter opens the owned excerpt view instead.
	t.Setenv("EDITOR", "")
	t.Setenv("VISUAL", "")
	d2, _ := reviewFixture(t)
	if action := d2.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter}); action != nil {
		t.Fatalf("action = %T, want nil while opening the excerpt", action)
	}
	if !d2.detail {
		t.Fatal("Enter without an editor did not open the excerpt view")
	}
	if len(d2.excerpt) == 0 {
		t.Fatal("excerpt is empty")
	}
}

func TestReadExcerpt(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	content := "one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\nnine\n"
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	lines, target, err := ReadExcerpt(dir, "f.txt", 5, 2)
	if err != nil {
		t.Fatalf("ReadExcerpt: %v", err)
	}
	if target < 0 || target >= len(lines) {
		t.Fatalf("target index %d out of range for %d lines", target, len(lines))
	}
	if lines[target] != "   5| five" {
		t.Fatalf("target line = %q", lines[target])
	}
	if len(lines) != 5 {
		t.Fatalf("lines = %d, want 5", len(lines))
	}

	if _, _, err := ReadExcerpt(dir, "missing.txt", 1, 2); err == nil {
		t.Fatal("ReadExcerpt succeeded on a missing file")
	}
}

// keyPress builds a printable key press.
func keyPress(s string) tea.KeyPressMsg {
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}
