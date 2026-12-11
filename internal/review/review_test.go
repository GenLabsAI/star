package review

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseCommand(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		text string
		kind Kind
		ok   bool
	}{
		{"/review", Changes, true},
		{"/security-review", Security, true},
		{" /review ", Changes, true},
		{"/review now", "", false},
		{"review", "", false},
	} {
		kind, ok := ParseCommand(tc.text)
		require.Equal(t, tc.ok, ok, tc.text)
		if ok {
			require.Equal(t, tc.kind, kind, tc.text)
		}
	}
}

func TestParseFindingsFromLiveLines(t *testing.T) {
	t.Parallel()
	text := strings.Join([]string{
		"Reading the caller now.",
		`REVIEW_FINDING {"severity":"major","title":"Changed limit breaks caller","file":"internal/limits/limits.go","line":12,"detail":"MaxItems is now 8 but the caller loops to 10.","suggestion":"Keep 10."}`,
		`REVIEW_FINDING {"severity":"nit","title":"Changed limit breaks caller","file":"./internal/limits/limits.go","line":12}`,
		"",
	}, "\n")

	findings := ParseFindings(text)
	require.Len(t, findings, 1, "a repeated identity is one finding")
	f := findings[0]
	require.Equal(t, Major, f.Severity)
	require.Equal(t, "internal/limits/limits.go", f.File)
	require.Equal(t, "internal/limits/limits.go:12", f.Location())
	require.NotEmpty(t, f.ID)
}

func TestParseFindingsIgnoresPartialAndMalformed(t *testing.T) {
	t.Parallel()
	text := `REVIEW_FINDING {"severity":"major","title":"Complete","file":"a.go","line":1}
REVIEW_FINDING {"severity":"major","title":"Partial","file":"b.go"`
	require.Len(t, ParseFindings(text), 1)
	require.False(t, Done(text))
}

func TestDoneSignal(t *testing.T) {
	t.Parallel()
	require.True(t, Done("finding\nREVIEW_DONE\n"))
	require.True(t, Done("**REVIEW_DONE**"))
	require.False(t, Done("REVIEW_DONE is not here yet"))
}

func TestParseFinalFallback(t *testing.T) {
	t.Parallel()
	text := "Review done.\n```json\n{\"findings\":[{\"severity\":\"blocker\",\"title\":\"Nil caller\",\"file\":\"a.go\",\"line\":4}]}\n```"
	findings := ParseFinal(text)
	require.Len(t, findings, 1)
	require.Equal(t, Blocker, findings[0].Severity)
	require.Equal(t, "Nil caller", findings[0].Title)
}

func TestFixTaskNamesOnlyChosenFindings(t *testing.T) {
	t.Parallel()
	first := normalize(Finding{Severity: Major, Title: "First", File: "a.go", Line: 2})
	second := normalize(Finding{Severity: Minor, Title: "Second", File: "b.go", Line: 9})
	task := FixTask([]Finding{first})
	require.Contains(t, task, "First")
	require.Contains(t, task, "a.go:2")
	require.NotContains(t, task, "Second")
	require.Contains(t, task, "Leave every other problem")
	_ = second
}
