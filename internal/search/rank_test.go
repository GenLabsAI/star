package search

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// day returns a fixed time so ranking is the same on every run.
func day(d int) time.Time {
	return time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC).AddDate(0, 0, -d)
}

func TestParseQuerySplitsWordsFromFilters(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name  string
		raw   string
		text  string
		terms []string
		since bool
		src   []string
		proj  string
	}{
		{
			name:  "plain words",
			raw:   "migration happy path",
			text:  "migration happy path",
			terms: []string{"migration", "happy", "path"},
		},
		{
			name:  "relative time",
			raw:   "since:week migration",
			text:  "migration",
			terms: []string{"migration"},
			since: true,
		},
		{
			name:  "duration and source",
			raw:   "since:24h source:cloud deploy",
			text:  "deploy",
			terms: []string{"deploy"},
			since: true,
			src:   []string{SourceCloud},
		},
		{
			name:  "project",
			raw:   "project:star timeout",
			text:  "timeout",
			terms: []string{"timeout"},
			proj:  "star",
		},
		{
			// A filter with a value we cannot read stays a word, so a typo
			// never silently hides results.
			name:  "unknown filter value stays text",
			raw:   "since:soon migration",
			text:  "since:soon migration",
			terms: []string{"since", "soon", "migration"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			q := ParseQuery(tt.raw, day(0))
			require.Equal(t, tt.text, q.Text)
			require.Equal(t, tt.terms, q.Terms)
			require.Equal(t, tt.since, q.Since > 0, "since should be set: %v", q.Since)
			if tt.src != nil {
				require.Equal(t, tt.src, q.Sources)
			} else {
				require.Nil(t, q.Sources)
			}
			require.Equal(t, tt.proj, q.Project)
		})
	}
}

// TestParseQueryDropsCommonWords guards the flood: the words every message
// contains must not be searched, or every session matches everything.
func TestParseQueryDropsCommonWords(t *testing.T) {
	t.Parallel()

	q := ParseQuery("how do i fix the timeout", day(0))
	require.Equal(t, []string{"fix", "timeout"}, q.Terms)
	require.False(t, q.AllCommon)

	// A query of nothing but common words has nothing to search, and says so
	// instead of returning the whole archive.
	q = ParseQuery("the and of", day(0))
	require.Empty(t, q.Terms)
	require.True(t, q.AllCommon)
	require.True(t, q.Empty())
}

func TestParseQuerySinceValues(t *testing.T) {
	t.Parallel()

	now := day(0)
	require.Equal(t, time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC).Unix(), ParseQuery("since:today x", now).Since)
	require.Equal(t, now.Add(-7*24*time.Hour).Unix(), ParseQuery("since:week x", now).Since)
	require.Equal(t, now.Add(-30*24*time.Hour).Unix(), ParseQuery("since:month x", now).Since)
	require.Equal(t, now.Add(-90*time.Minute).Unix(), ParseQuery("since:90m x", now).Since)
	require.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Unix(), ParseQuery("since:2026-12-01 x", now).Since)
}

func TestParseSources(t *testing.T) {
	t.Parallel()

	require.Equal(t, []string{SourceLocal, SourceCloud}, ParseQuery("source:all x", day(0)).Sources)
	require.Equal(t, []string{SourceLocal}, ParseQuery("source:local x", day(0)).Sources)
	require.Equal(t, []string{SourceCloud}, ParseQuery("source:cloud x", day(0)).Sources)
	require.Nil(t, ParseQuery("source:elsewhere x", day(0)).Sources, "an unknown source is text, not a filter")
	require.Equal(t, "source:elsewhere x", ParseQuery("source:elsewhere x", day(0)).Text)
}

// TestRankOrderIsphraseThenAllWordsThenSome is the heart of the relevance
// work: a whole-phrase match wins, then a hit with every word, then a hit with
// one of them.
func TestRankOrderIsPhraseThenAllWordsThenSome(t *testing.T) {
	t.Parallel()

	now := day(0)
	q := ParseQuery("migration happy path", now)
	results := Rank(q, []Candidate{
		{SessionID: "s3", Part: PartMessage, Text: "a happy migration path debugging session", Time: now.Unix() - 10},
		{SessionID: "s2", Part: PartMessage, Text: "the migration happy path still fails sometimes", Time: now.Unix()},
		{SessionID: "s1", Part: PartMessage, Text: "start with the happy path", Time: now.Unix()},
	}, now)

	require.Len(t, results, 3)
	require.Equal(t, "s2", results[0].SessionID, "a phrase match ranks first")
	require.Equal(t, "s3", results[1].SessionID, "all the words beat one of them")
	require.Equal(t, "s1", results[2].SessionID)
}

// TestRankWeighsTheUsersOwnWordsAboveToolOutput guards the field weights: the
// same words count more where the user wrote them.
func TestRankWeighsTheUsersOwnWordsAboveToolOutput(t *testing.T) {
	t.Parallel()

	now := day(0)
	q := ParseQuery("timeout reconnect", now)
	text := "the timeout then the reconnect fired twice"
	results := Rank(q, []Candidate{
		{SessionID: "tool", SessionTitle: "tool", Part: PartOutput, Text: strings.Repeat("log line\n", 400) + text, Time: now.Unix()},
		{SessionID: "user", SessionTitle: "user", Part: PartMessage, Text: "please look: " + text, Time: now.Unix()},
		{SessionID: "answer", SessionTitle: "answer", Part: PartAnswer, Text: "I think " + text, Time: now.Unix()},
	}, now)

	require.Len(t, results, 3)
	require.Equal(t, "user", results[0].SessionID)
	require.Equal(t, "answer", results[1].SessionID)
	require.Equal(t, "tool", results[2].SessionID)
	require.Greater(t, results[0].Rank, results[2].Rank)
}

// TestRankTitleBeatsPassingMention guards that the session's own name is worth
// more than a mention somewhere in its text.
func TestRankTitleBeatsPassingMention(t *testing.T) {
	t.Parallel()

	now := day(0)
	q := ParseQuery("checkout", now)
	results := Rank(q, []Candidate{
		{SessionID: "mention", Part: PartOutput, Text: "the word checkout appears once here", Time: now.Unix()},
		{SessionID: "title", Part: PartTitle, Text: "Checkout", Time: now.Unix()},
	}, now)

	require.Len(t, results, 2)
	require.Equal(t, "title", results[0].SessionID)
	require.Equal(t, KindSession, results[0].Kind)
	require.Equal(t, "title", results[0].PartLabel)
}

// TestRankDropsWeakMatches is the "not a thousand results" rule: a single word
// buried in tool output is not a hit worth showing.
func TestRankDropsWeakMatches(t *testing.T) {
	t.Parallel()

	now := day(0)
	q := ParseQuery("websocket reconnect backoff", now)
	results := Rank(q, []Candidate{
		{SessionID: "weak", Part: PartOutput, Text: strings.Repeat("noise ", 500) + "websocket closed", Time: now.Unix()},
		{SessionID: "strong", Part: PartMessage, Text: "the websocket reconnect backoff is too short", Time: now.Unix()},
	}, now)

	require.Len(t, results, 1, "the one-word tool-output mention is dropped")
	require.Equal(t, "strong", results[0].SessionID)
}

// TestRankDropsUnrelatedText guards against padding a list with rows that only
// look like hits.
func TestRankDropsUnrelatedText(t *testing.T) {
	t.Parallel()

	now := day(0)
	q := ParseQuery("billing invoice", now)
	results := Rank(q, []Candidate{
		{SessionID: "other", Part: PartMessage, Text: "the deploy script needs a new port", Time: now.Unix()},
		{SessionID: "empty", Part: PartMessage, Text: "   ", Time: now.Unix()},
	}, now)

	require.Empty(t, results)
}

// TestRankToleratesPartialWordsAndTypos covers the forgiving half: while a word
// is still being typed, and when it is misspelled once.
func TestRankToleratesPartialWordsAndTypos(t *testing.T) {
	t.Parallel()

	now := day(0)
	candidates := []Candidate{
		{SessionID: "exact", Part: PartMessage, Text: "the migration is done", Time: now.Unix()},
	}

	partial := Rank(ParseQuery("migra", now), candidates, now)
	require.Len(t, partial, 1, "a half-typed word still finds the session")

	typo := Rank(ParseQuery("migratoin", now), candidates, now)
	require.Len(t, typo, 1, "one swapped letter still finds the session")

	// Tolerated, never preferred: for the same text, the misspelled query
	// scores below the correctly spelled one.
	exact := Rank(ParseQuery("migration", now), candidates, now)
	typoed := Rank(ParseQuery("migratoin", now), candidates, now)
	require.Len(t, exact, 1)
	require.Len(t, typoed, 1)
	require.Greater(t, exact[0].Rank, typoed[0].Rank)
}

// TestRankSnippetShowsMatchedWords guards the useful line per result: the words
// that matched are marked, and the line stays one line.
func TestRankSnippetShowsMatchedWords(t *testing.T) {
	t.Parallel()

	now := day(0)
	q := ParseQuery("happy path", now)
	results := Rank(q, []Candidate{{
		SessionID: "s1",
		Part:      PartAnswer,
		Text:      strings.Repeat("context before the match.\n", 10) + "The migration happy path is green now.\n" + strings.Repeat("more text after.\n", 20),
		Time:      now.Unix(),
	}}, now)

	require.Len(t, results, 1)
	snippet := results[0].Snippet
	require.Contains(t, snippet, "{{happy}}")
	require.Contains(t, snippet, "{{path}}")
	require.NotContains(t, snippet, "\n", "a snippet is one line")
	require.LessOrEqual(t, len([]rune(snippet)), snippetWidth+10)
	require.Contains(t, snippet, "…", "text cut on both sides is marked")
	require.Equal(t, "agent answer", results[0].PartLabel)
}

func TestRankCollapsesDuplicateRows(t *testing.T) {
	t.Parallel()

	now := day(0)
	q := ParseQuery("checkout", now)
	results := Rank(q, []Candidate{
		{SessionID: "s1", SessionTitle: "Fix checkout", Part: PartMessage, Text: "checkout is dead", Time: now.Unix()},
		{SessionID: "s2", SessionTitle: "Fix checkout", Part: PartMessage, Text: "checkout is dead", Time: now.Unix() - 10},
	}, now)

	require.Len(t, results, 1, "the same title and excerpt is one row")
	require.Equal(t, "s1", results[0].SessionID, "the newer row wins")
}

func TestRankTieBreaksOnTime(t *testing.T) {
	t.Parallel()

	now := day(0)
	q := ParseQuery("timeout", now)
	results := Rank(q, []Candidate{
		{SessionID: "old", SessionTitle: "old", Part: PartMessage, Text: "a timeout in the old build", Time: now.Add(-90 * 24 * time.Hour).Unix()},
		{SessionID: "new", SessionTitle: "new", Part: PartMessage, Text: "a timeout in the new build", Time: now.Unix()},
	}, now)

	require.Len(t, results, 2)
	require.Equal(t, "new", results[0].SessionID)
}

// TestCollapseTitles guards the row a session gets: the same session is not
// listed once as a title and again as a message.
func TestCollapseTitles(t *testing.T) {
	t.Parallel()

	results := []Result{
		{SessionID: "s1", Part: PartTitle, Rank: 1.2},
		{SessionID: "s1", Part: PartMessage, Rank: 0.9},
		{SessionID: "s2", Part: PartTitle, Rank: 0.8},
		{SessionID: "s3", Part: PartOutput, Rank: 0.4},
	}
	out := CollapseTitles(results)
	require.Len(t, out, 3)
	require.Equal(t, PartMessage, out[0].Part, "the message row carries the session title")
	require.Equal(t, "s2", out[1].SessionID, "a title-only session keeps its title row")
}

func TestCapTitles(t *testing.T) {
	t.Parallel()

	results := []Result{
		{SessionID: "t1", Part: PartTitle},
		{SessionID: "t2", Part: PartTitle},
		{SessionID: "t3", Part: PartTitle},
		{SessionID: "m1", Part: PartMessage},
	}
	capped := CapTitles(results, 2)
	require.Len(t, capped, 3)
	require.Equal(t, "t2", capped[1].SessionID)
	require.Equal(t, "m1", capped[2].SessionID)

	require.Equal(t, 1, len(CapTitles([]Result{{SessionID: "only", Part: PartTitle}}, 0)),
		"a title-only result keeps its best title")
}

func TestMatchExpressionQuotesSyntax(t *testing.T) {
	t.Parallel()

	expr := matchExpression([]string{"NEAR(foo", `bar"baz`, "AND"}, matchAll)
	require.Equal(t, `"NEAR(foo"* AND "bar""baz"* AND "AND"*`, expr)

	require.Equal(t, `"a"* OR "b"*`, matchExpression([]string{"a", "b"}, matchAny))
	require.Equal(t, `"migr"*`, matchExpression([]string{"migration"}, matchLoose))
}

func TestWordStrength(t *testing.T) {
	t.Parallel()

	require.Equal(t, 1.0, wordStrength("migration", "migration"))
	require.Equal(t, 0.85, wordStrength("migration", "migra"), "still typing")
	require.Equal(t, 0.8, wordStrength("migration", "migrations"), "plural typed")
	require.Equal(t, 0.7, wordStrength("migrating", "migration"), "same stem")
	require.Equal(t, 0.7, wordStrength("deploment", "deployment"), "a letter left out")
	require.Equal(t, 0.6, wordStrength("deplyoment", "deployment"), "one swapped letter") //nolint:misspell
	require.Equal(t, 0.0, wordStrength("checkout", "websocket"))
	require.Equal(t, 0.0, wordStrength("checklist", "checkout"), "a different word, not a typo")
	require.Equal(t, 0.0, wordStrength("ab", "migration"))
}
