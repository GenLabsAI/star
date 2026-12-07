package review

import (
	"errors"
	"strings"
	"testing"
)

func TestParseValidFindings(t *testing.T) {
	t.Parallel()

	raw := `{"findings":[
		{"file":"internal/review/review.go","line":42,"severity":"error","message":"the error is dropped","fix":"return err"},
		{"file":"main.go","line":0,"severity":"Warning","message":"no timeout","fix":""},
		{"file":"./a/b.go","line":7,"severity":"note","message":"use errors.Is"}
	]}`
	findings, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(findings) != 3 {
		t.Fatalf("len = %d, want 3", len(findings))
	}
	if findings[0].Severity != SeverityError || findings[0].Line != 42 || findings[0].Fix != "return err" {
		t.Fatalf("first finding = %+v", findings[0])
	}
	if findings[1].Severity != SeverityWarning {
		t.Fatalf("severity = %q, want warning (case-insensitive)", findings[1].Severity)
	}
	if findings[2].File != "a/b.go" {
		t.Fatalf("file = %q, want a/b.go (./ stripped)", findings[2].File)
	}
}

func TestParseToleratesFenceAndProse(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"fence": "```json\n{\"findings\":[{\"file\":\"a.go\",\"line\":1,\"severity\":\"note\",\"message\":\"m\"}]}\n```",
		"prose": "Here is what I found.\n{\"findings\":[{\"file\":\"a.go\",\"line\":1,\"severity\":\"note\",\"message\":\"m\"}]}\nHope that helps.",
		"array": `[{"file":"a.go","line":1,"severity":"note","message":"m"}]`,
		"b/a":   `{"findings":[{"file":"b/a.go","line":2,"severity":"error","message":"m"}]}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			findings, err := Parse(raw)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if len(findings) != 1 {
				t.Fatalf("len = %d, want 1", len(findings))
			}
			if name == "b/a" && findings[0].File != "b/a.go" {
				t.Fatalf("file = %q, want b/a.go left for the reviewer to remap", findings[0].File)
			}
		})
	}
}

func TestParseDeduplicates(t *testing.T) {
	t.Parallel()

	raw := `{"findings":[
		{"file":"a.go","line":1,"severity":"error","message":"Dropped error."},
		{"file":"a.go","line":9,"severity":"error","message":"dropped   error"}
	]}`
	findings, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(findings) != 1 {
		t.Fatalf("len = %d, want 1 after dedupe", len(findings))
	}
}

func TestParseRejectsMalformedFindings(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"missing file":     `{"findings":[{"line":1,"severity":"error","message":"m"}]}`,
		"absolute file":    `{"findings":[{"file":"/etc/passwd","line":1,"severity":"error","message":"m"}]}`,
		"parent traversal": `{"findings":[{"file":"../../etc/passwd","line":1,"severity":"error","message":"m"}]}`,
		"negative line":    `{"findings":[{"file":"a.go","line":-2,"severity":"error","message":"m"}]}`,
		"bad severity":     `{"findings":[{"file":"a.go","line":1,"severity":"blocker","message":"m"}]}`,
		"missing severity": `{"findings":[{"file":"a.go","line":1,"message":"m"}]}`,
		"missing message":  `{"findings":[{"file":"a.go","line":1,"severity":"error","message":"   "}]}`,
		"not json":         `I looked at the code and it seems fine.`,
		"broken json":      `{"findings":[{"file":"a.go",`,
		"empty":            ``,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			findings, err := Parse(raw)
			if err == nil {
				t.Fatalf("Parse(%q) = %+v, want error", raw, findings)
			}
			if !errors.Is(err, ErrUnparseable) {
				t.Fatalf("error = %v, want ErrUnparseable", err)
			}
			if len(findings) != 0 {
				t.Fatalf("returned %d findings with an error", len(findings))
			}
		})
	}
}

func TestParseEmptyFindingsIsValid(t *testing.T) {
	t.Parallel()

	findings, err := Parse(`{"findings":[]}`)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("len = %d, want 0", len(findings))
	}
}

func TestParseDetectsRefusal(t *testing.T) {
	t.Parallel()

	_, err := Parse("I can't help with reviewing code that appears designed to attack a system.")
	if !errors.Is(err, ErrRefused) {
		t.Fatalf("error = %v, want ErrRefused", err)
	}
}

func TestParseOneLineMessage(t *testing.T) {
	t.Parallel()

	raw := `{"findings":[{"file":"a.go","line":1,"severity":"error","message":"  two\nlines   here "}]}`
	findings, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if findings[0].Message != "two lines here" {
		t.Fatalf("message = %q", findings[0].Message)
	}
	if strings.ContainsAny(findings[0].Message, "\n\r") {
		t.Fatal("message still contains a newline")
	}
}
