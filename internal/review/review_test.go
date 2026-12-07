package review

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeSource struct {
	input Input
	err   error
}

func (f fakeSource) Collect(context.Context, Target) (Input, error) {
	return f.input, f.err
}

func fakeComplete(reply string, err error) CompleteFunc {
	return func(context.Context, string, string) (string, error) {
		return reply, err
	}
}

func TestReviewerRunValidatesAndSorts(t *testing.T) {
	t.Parallel()

	var gotPrompt string
	reviewer := &Reviewer{
		Source: fakeSource{input: Input{
			Text:  "diff --git a/a.go b/a.go",
			Files: []string{"a.go"},
			Label: "uncommitted changes",
		}},
		Complete: func(_ context.Context, system, prompt string) (string, error) {
			if !strings.Contains(system, "read-only") {
				t.Fatalf("system prompt lost its read-only rule: %q", system)
			}
			gotPrompt = prompt
			return `{"findings":[
				{"file":"a.go","line":9,"severity":"note","message":"note one"},
				{"file":"a.go","line":3,"severity":"error","message":"bad error"}
			]}`, nil
		},
	}

	result, err := reviewer.Run(context.Background(), Request{Mode: ModeReview, Target: Uncommitted()})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Findings) != 2 {
		t.Fatalf("findings = %d, want 2", len(result.Findings))
	}
	if result.Findings[0].Severity != SeverityError {
		t.Fatalf("first finding = %+v, want the error first", result.Findings[0])
	}
	errs, warnings, notes := result.Counts()
	if errs != 1 || warnings != 0 || notes != 1 {
		t.Fatalf("counts = %d/%d/%d", errs, warnings, notes)
	}
	if result.Bytes == 0 || len(result.Files) != 1 {
		t.Fatalf("result metadata = %+v", result)
	}
	if !strings.Contains(gotPrompt, "uncommitted changes") || !strings.Contains(gotPrompt, "diff --git") {
		t.Fatalf("prompt missing target or diff: %q", gotPrompt)
	}
}

func TestReviewerSecurityPrompt(t *testing.T) {
	t.Parallel()

	var system string
	reviewer := &Reviewer{
		Source: fakeSource{input: Input{Text: "code", Label: "p"}},
		Complete: func(_ context.Context, s, _ string) (string, error) {
			system = s
			return `{"findings":[]}`, nil
		},
	}
	if _, err := reviewer.Run(context.Background(), Request{Mode: ModeSecurity, Target: Path("p")}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, want := range []string{"injection", "secret", "authorization", "deserialisation", "path traversal"} {
		if !strings.Contains(strings.ToLower(system), want) {
			t.Fatalf("security prompt missing %q:\n%s", want, system)
		}
	}
}

func TestReviewerUnhappyPaths(t *testing.T) {
	t.Parallel()

	t.Run("no changes", func(t *testing.T) {
		t.Parallel()
		reviewer := &Reviewer{
			Source:   fakeSource{input: Input{Text: "   \n"}},
			Complete: fakeComplete(`{"findings":[]}`, nil),
		}
		_, err := reviewer.Run(context.Background(), Request{Target: Uncommitted()})
		if !errors.Is(err, ErrNoChanges) {
			t.Fatalf("error = %v, want ErrNoChanges", err)
		}
	})

	t.Run("source error", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("git exploded")
		reviewer := &Reviewer{Source: fakeSource{err: boom}, Complete: fakeComplete("", nil)}
		_, err := reviewer.Run(context.Background(), Request{Target: Uncommitted()})
		if !errors.Is(err, boom) {
			t.Fatalf("error = %v, want the source error", err)
		}
	})

	t.Run("model refusal", func(t *testing.T) {
		t.Parallel()
		reviewer := &Reviewer{
			Source:   fakeSource{input: Input{Text: "code"}},
			Complete: fakeComplete("", ErrRefused),
		}
		_, err := reviewer.Run(context.Background(), Request{Target: Uncommitted()})
		if !errors.Is(err, ErrRefused) {
			t.Fatalf("error = %v, want ErrRefused", err)
		}
	})

	t.Run("unparseable reply", func(t *testing.T) {
		t.Parallel()
		reviewer := &Reviewer{
			Source:   fakeSource{input: Input{Text: "code"}},
			Complete: fakeComplete("I think it looks fine, mostly.", nil),
		}
		_, err := reviewer.Run(context.Background(), Request{Target: Uncommitted()})
		if !errors.Is(err, ErrUnparseable) {
			t.Fatalf("error = %v, want ErrUnparseable", err)
		}
	})

	t.Run("invalid finding in reply", func(t *testing.T) {
		t.Parallel()
		reviewer := &Reviewer{
			Source:   fakeSource{input: Input{Text: "code"}},
			Complete: fakeComplete(`{"findings":[{"file":"a.go","line":1,"severity":"fatal","message":"m"}]}`, nil),
		}
		_, err := reviewer.Run(context.Background(), Request{Target: Uncommitted()})
		if !errors.Is(err, ErrUnparseable) {
			t.Fatalf("error = %v, want ErrUnparseable", err)
		}
	})

	t.Run("no model client", func(t *testing.T) {
		t.Parallel()
		reviewer := &Reviewer{Source: fakeSource{input: Input{Text: "code"}}}
		if _, err := reviewer.Run(context.Background(), Request{Target: Uncommitted()}); err == nil {
			t.Fatal("Run succeeded without a model client")
		}
	})

	t.Run("unknown mode", func(t *testing.T) {
		t.Parallel()
		reviewer := &Reviewer{
			Source:   fakeSource{input: Input{Text: "code"}},
			Complete: fakeComplete(`{"findings":[]}`, nil),
		}
		if _, err := reviewer.Run(context.Background(), Request{Mode: "audit", Target: Uncommitted()}); err == nil {
			t.Fatal("Run accepted an unknown mode")
		}
	})
}

func TestReviewerRepairsOneUnparseableReply(t *testing.T) {
	t.Parallel()

	calls := 0
	var repairPrompt string
	complete := func(_ context.Context, _, prompt string) (string, error) {
		calls++
		if calls == 1 {
			// The live failure this guards against: a bare word where a
			// JSON value belongs.
			return `{"findings":[{"file":"a.go","line":unknown,"severity":"error","message":"m"}]}`, nil
		}
		repairPrompt = prompt
		return `{"findings":[{"file":"a.go","line":3,"severity":"error","message":"m"}]}`, nil
	}

	reviewer := &Reviewer{
		Source:   fakeSource{input: Input{Text: "code"}},
		Complete: complete,
	}
	result, err := reviewer.Run(context.Background(), Request{Target: Uncommitted()})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if calls != 2 {
		t.Fatalf("model calls = %d, want 2", calls)
	}
	if len(result.Findings) != 1 || result.Findings[0].Line != 3 {
		t.Fatalf("findings = %+v, want the repaired finding", result.Findings)
	}
	if !strings.Contains(repairPrompt, "could not be read") {
		t.Fatal("repair prompt does not tell the model what failed")
	}
}

func TestReviewerRepairAttemptsOnce(t *testing.T) {
	t.Parallel()

	calls := 0
	reviewer := &Reviewer{
		Source: fakeSource{input: Input{Text: "code"}},
		Complete: func(context.Context, string, string) (string, error) {
			calls++
			return "still not JSON", nil
		},
	}
	_, err := reviewer.Run(context.Background(), Request{Target: Uncommitted()})
	if !errors.Is(err, ErrUnparseable) {
		t.Fatalf("error = %v, want ErrUnparseable", err)
	}
	if calls != 2 {
		t.Fatalf("model calls = %d, want 2 (one repair, then report)", calls)
	}
}

func TestReviewerCapsFindings(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	b.WriteString(`{"findings":[`)
	for i := 0; i < MaxFindings+5; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"file":"a.go","line":1,"severity":"note","message":"finding `)
		b.WriteString(itoa(i))
		b.WriteString(`"}`)
	}
	b.WriteString(`]}`)

	reviewer := &Reviewer{
		Source:   fakeSource{input: Input{Text: "code"}},
		Complete: fakeComplete(b.String(), nil),
	}
	result, err := reviewer.Run(context.Background(), Request{Target: Uncommitted()})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(result.Findings) != MaxFindings {
		t.Fatalf("findings = %d, want %d", len(result.Findings), MaxFindings)
	}
	if result.Dropped != 5 {
		t.Fatalf("dropped = %d, want 5", result.Dropped)
	}
}

func TestTooLargeErrorNamesLimitAndEffect(t *testing.T) {
	t.Parallel()

	err := &TooLargeError{Bytes: 400 * 1024, Limit: MaxDiffBytes, Label: "uncommitted changes"}
	msg := err.Error()
	if !strings.Contains(msg, "400 KB") || !strings.Contains(msg, "200 KB") {
		t.Fatalf("message does not name the sizes: %q", msg)
	}
	if !strings.Contains(msg, "nothing was sent") {
		t.Fatalf("message does not say what it did: %q", msg)
	}
}
