package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

// fixture is a real SQLite database with the search index in it, so these
// tests exercise the query the app runs, not a stand-in.
type fixture struct {
	ctx context.Context
	db  *sql.DB
	svc Service
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	t.Cleanup(db.ResetPool)

	dataDir := t.TempDir()
	conn, err := db.Connect(context.Background(), dataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(dataDir) })

	return &fixture{
		ctx: context.Background(),
		db:  conn,
		svc: NewService(conn, nil),
	}
}

// session inserts a session with the given title and last update.
func (f *fixture) session(t *testing.T, id, title string, updated time.Time) {
	t.Helper()
	_, err := f.db.ExecContext(f.ctx, `
		INSERT INTO sessions (
			id, title, message_count, prompt_tokens, completion_tokens,
			cost, updated_at, created_at
		) VALUES (?, ?, 0, 0, 0, 0, ?, ?)
	`, id, title, updated.Unix(), updated.Unix())
	require.NoError(t, err)
}

// say stores one message: it writes the row so the hit carries its time, then
// indexes it exactly as a saved message is indexed.
func (f *fixture) say(t *testing.T, sessionID, id string, role message.MessageRole, at time.Time, parts ...message.ContentPart) {
	t.Helper()
	encoded, err := json.Marshal(parts)
	require.NoError(t, err)
	_, err = f.db.ExecContext(f.ctx, `
		INSERT INTO messages (id, session_id, role, parts, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`, id, sessionID, string(role), string(encoded), at.Unix(), at.Unix())
	require.NoError(t, err)
	require.NoError(t, f.svc.Index(f.ctx, message.Message{
		ID:        id,
		SessionID: sessionID,
		Role:      role,
		Parts:     parts,
	}))
}

func text(s string) message.TextContent { return message.TextContent{Text: s} }

func TestIndexAndSearchAcrossSessions(t *testing.T) {
	f := newFixture(t)
	now := time.Now()

	f.session(t, "s1", "Migration work", now)
	f.say(t, "s1", "m1", message.User, now, text("The migration happy path and search index are working."))

	// Indexing twice must not duplicate rows.
	require.NoError(t, f.svc.Index(f.ctx, message.Message{
		ID: "m1", SessionID: "s1", Role: message.User,
		Parts: []message.ContentPart{text("The migration happy path and search index are working.")},
	}))
	var count int
	require.NoError(t, f.db.QueryRowContext(f.ctx,
		`SELECT count(*) FROM messages_fts WHERE message_id = ?`, "m1",
	).Scan(&count))
	require.Equal(t, 1, count)

	results, err := f.svc.Search(f.ctx, "migration", SearchOpts{})
	require.NoError(t, err)
	// The title and the message both match, but the row carries the session
	// title already, so the session is listed once: the message row wins.
	require.Len(t, results, 1)

	hit := results[0]
	require.Equal(t, KindMessage, hit.Kind)
	require.Equal(t, PartMessage, hit.Part)
	require.Equal(t, "your message", hit.PartLabel)
	require.Equal(t, "m1", hit.MessageID)
	require.Equal(t, "s1", hit.SessionID)
	require.Equal(t, "Migration work", hit.SessionTitle)
	require.Contains(t, hit.Snippet, "{{migration}}")
	require.Greater(t, hit.Rank, 0.0)
	require.Equal(t, "Migration work", hit.SessionTitle)
	require.Equal(t, now.Unix(), hit.Time)

	results, err = f.svc.Search(f.ctx, "happy", SearchOpts{SessionID: "s2"})
	require.NoError(t, err)
	require.Empty(t, results, "session filtering must exclude other sessions")

	require.NoError(t, f.svc.Remove(f.ctx, "m1"))
	results, err = f.svc.Search(f.ctx, "happy", SearchOpts{})
	require.NoError(t, err)
	require.Empty(t, results)
}

// TestSearchLabelsThePartOfTheSession is the "which part did it come from"
// promise: a command, its output, the agent's answer and the user's words are
// told apart, so the row reads right without opening anything.
func TestSearchLabelsThePartOfTheSession(t *testing.T) {
	f := newFixture(t)
	now := time.Now()

	f.session(t, "s1", "Deploy notes", now)
	f.say(t, "s1", "m1", message.User, now,
		text("Please run the deploy script"),
		message.ShellCommand{Command: "./scripts/deploy-prod.sh", Output: "uploaded 12 files", ExitCode: 0},
	)
	f.say(t, "s1", "m2", message.Assistant, now,
		text("The deploy finished and the health check is green"),
		message.ReasoningContent{Thinking: "the deploy might have skipped the cache step"},
		message.ToolResult{ToolCallID: "c1", Name: "view", Content: "scripts/deploy-prod.sh contains the rsync call"},
	)

	byPart := map[string]Result{}
	results, err := f.svc.Search(f.ctx, "deploy", SearchOpts{Limit: 20})
	require.NoError(t, err)
	for _, r := range results {
		if r.Part != PartTitle {
			byPart[r.Part] = r
		}
	}

	for _, part := range []string{PartMessage, PartCommand, PartOutput, PartAnswer, PartReasoning} {
		require.Contains(t, byPart, part, "a hit from the %s part must be labelled", part)
		require.Equal(t, PartLabel(part), byPart[part].PartLabel)
	}
	require.Contains(t, byPart[PartCommand].Snippet, "{{deploy}}")
	require.Equal(t, "m1", byPart[PartCommand].MessageID)
	require.Equal(t, "user", byPart[PartCommand].Role)
}

// TestSearchFindsTitlesWithoutMessages covers a session that matches by title
// only: the hit carries the session's last-update time and the title as its
// excerpt, so a user can pick it without opening anything.
func TestSearchFindsTitlesWithoutMessages(t *testing.T) {
	f := newFixture(t)

	updated := time.Now().Add(-time.Hour)
	f.session(t, "s2", "Deploy checklist for Friday", updated)

	results, err := f.svc.Search(f.ctx, "checklist", SearchOpts{})
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, KindSession, results[0].Kind)
	require.Equal(t, updated.Unix(), results[0].Time, "a title hit is timed by the session's last update")
	require.Empty(t, results[0].MessageID)
	require.Equal(t, "Deploy {{checklist}} for Friday", results[0].Snippet)

	// The session's own ID scopes a search to its messages, so a title hit
	// must not leak into a scoped search.
	results, err = f.svc.Search(f.ctx, "checklist", SearchOpts{SessionID: "s2"})
	require.NoError(t, err)
	require.Empty(t, results)
}

// TestSearchTitleHitsDoNotCrowdOutMessages guards the split: a query that
// matches many titles still returns message hits, which are the reason the
// search exists.
func TestSearchTitleHitsDoNotCrowdOutMessages(t *testing.T) {
	f := newFixture(t)
	now := time.Now()

	for i := 0; i < 20; i++ {
		f.session(t, fmt.Sprintf("title-%c", 'a'+i), fmt.Sprintf("billing bug %c", 'a'+i), now)
	}
	f.session(t, "msg-session", "Unrelated notes", now)
	f.say(t, "msg-session", "m-billing", message.User, now, text("The billing bug is a rounding error."))

	results, err := f.svc.Search(f.ctx, "billing", SearchOpts{Limit: 8})
	require.NoError(t, err)
	require.Len(t, results, 3)

	titles, messages := 0, 0
	for _, r := range results {
		switch r.Kind {
		case KindSession:
			titles++
		case KindMessage:
			messages++
		}
	}
	require.Equal(t, 2, titles, "title hits are capped at a quarter of the limit")
	require.Equal(t, 1, messages)
	require.Equal(t, "m-billing", results[len(results)-1].MessageID)
}

// TestSearchAcceptsQuotesAndBrackets guards that a query is searched as
// literal text rather than FTS5 syntax. Quotes, brackets, parentheses,
// asterisks and boolean keywords used to make SQLite reject the whole MATCH,
// which the search dialog surfaced as "Search unavailable".
func TestSearchAcceptsQuotesAndBrackets(t *testing.T) {
	f := newFixture(t)
	now := time.Now()

	f.session(t, "s1", "Migration work", now)
	f.say(t, "s1", "m1", message.User, now,
		text(`The migration "happy path" handles [brackets] and (parens) too.`))

	for _, query := range []string{
		`[brackets]`,
		`migration "happy`,
		`"happy path"`,
		`(parens)`,
		`migration AND`,
		`*`,
		`foo"bar`,
		`NEAR(migration brackets)`,
		`migra`,
		`MIGRATOIN`,
	} {
		_, err := f.svc.Search(f.ctx, query, SearchOpts{})
		require.NoError(t, err, "query %q must not fail", query)
	}

	results, err := f.svc.Search(f.ctx, `[brackets]`, SearchOpts{})
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, "m1", results[0].MessageID)

	results, err = f.svc.Search(f.ctx, `MIGRATION`, SearchOpts{})
	require.NoError(t, err)
	require.Len(t, results, 1, "queries stay case-insensitive")
	require.Equal(t, "m1", results[0].MessageID)

	results, err = f.svc.Search(f.ctx, `[]`, SearchOpts{})
	require.NoError(t, err)
	require.Empty(t, results, "a query with no searchable characters matches nothing")
}

// TestSearchRanksRelevanceAboveDate is the owner's first rule: the best match
// comes first, even when a worse match is newer.
func TestSearchRanksRelevanceAboveDate(t *testing.T) {
	f := newFixture(t)
	now := time.Now()
	old := now.AddDate(0, 0, -20)

	f.session(t, "s-old", "Migration work", old)
	f.session(t, "s-new", "Unrelated notes", now)
	f.say(t, "s-old", "m-old", message.User, old, text("the migration happy path is finally green"))
	f.say(t, "s-new", "m-new", message.User, now, text("a migration ran, and the cache was cold"))

	results, err := f.svc.Search(f.ctx, "migration happy path", SearchOpts{Limit: 10})
	require.NoError(t, err)
	require.NotEmpty(t, results)
	require.Equal(t, "m-old", results[0].MessageID, "the exact phrase wins over a newer partial match")
	require.Contains(t, results[0].Snippet, "{{migration}}")

	// The newer session has one word of three, which is a passing mention,
	// so it is dropped instead of being offered as a hit.
	for _, r := range results {
		require.NotEqual(t, "m-new", r.MessageID)
	}
}

// TestSearchNarrowsWhileTyping covers the list narrowing as each letter lands.
func TestSearchNarrowsWhileTyping(t *testing.T) {
	f := newFixture(t)
	now := time.Now()

	f.session(t, "s1", "Billing", now)
	f.say(t, "s1", "m1", message.User, now, text("the migration is done"))
	f.say(t, "s1", "m2", message.User, now, text("the migration and the minute counter"))

	counts := make([]int, 0, 4)
	for _, query := range []string{"mig", "migra", "migrat", "migration"} {
		results, err := f.svc.Search(f.ctx, query, SearchOpts{})
		require.NoError(t, err)
		counts = append(counts, len(results))
	}
	require.Equal(t, counts[0], counts[3], "every step still finds the same two rows")
	require.GreaterOrEqual(t, counts[0], counts[3])
	require.NotZero(t, counts[3])

	// One word of three is a passing mention, not a match, so it is dropped
	// instead of padding the list with near-nonsense.
	results, err := f.svc.Search(f.ctx, "migration zzzznotaword anotherjunk", SearchOpts{})
	require.NoError(t, err)
	require.Empty(t, results)

	// Words that are nowhere narrow to nothing, rather than keeping the
	// previous list.
	results, err = f.svc.Search(f.ctx, "zzzznotaword anotherjunk", SearchOpts{})
	require.NoError(t, err)
	require.Empty(t, results)
}

// TestSearchDropsWeakMatches is the "not a thousand results" rule, end to end:
// one word deep in a wall of tool output is not a hit worth showing.
func TestSearchDropsWeakMatches(t *testing.T) {
	f := newFixture(t)
	now := time.Now()

	f.session(t, "s1", "A long build", now)
	f.say(t, "s1", "m-noise", message.Tool, now,
		message.ToolResult{ToolCallID: "c1", Name: "bash", Content: strings.Repeat("compiling package\n", 400) + "websocket closed"})
	f.say(t, "s1", "m-real", message.User, now,
		text("the websocket reconnect backoff is too short"))

	results, err := f.svc.Search(f.ctx, "websocket reconnect backoff", SearchOpts{})
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, "m-real", results[0].MessageID)
}

// TestSearchFiltersByTime covers the rough time filter, both as a flag and as a
// word in the query.
func TestSearchFiltersByTime(t *testing.T) {
	f := newFixture(t)
	now := time.Now()

	f.session(t, "s-old", "Old deploy", now.AddDate(0, 0, -40))
	f.session(t, "s-new", "New deploy", now)
	f.say(t, "s-old", "m-old", message.User, now.AddDate(0, 0, -40), text("the deploy used the old key"))
	f.say(t, "s-new", "m-new", message.User, now, text("the deploy used the new key"))

	since := now.AddDate(0, 0, -7).Unix()
	results, err := f.svc.Search(f.ctx, "deploy", SearchOpts{Since: since})
	require.NoError(t, err)
	require.NotEmpty(t, results)
	for _, r := range results {
		require.GreaterOrEqual(t, r.Time, since)
	}

	results, err = f.svc.Search(f.ctx, "deploy since:week", SearchOpts{})
	require.NoError(t, err)
	require.NotEmpty(t, results)
	for _, r := range results {
		require.GreaterOrEqual(t, r.Time, since)
	}
}

// TestSearchCloudOnlySearchesNothing guards that a cloud-only filter does not
// quietly return local hits, or pretend cloud sessions were searched.
func TestSearchCloudOnlySearchesNothing(t *testing.T) {
	f := newFixture(t)
	now := time.Now()
	f.session(t, "s1", "Deploy notes", now)
	f.say(t, "s1", "m1", message.User, now, text("the deploy is done"))

	results, err := f.svc.Search(f.ctx, "deploy source:cloud", SearchOpts{})
	require.NoError(t, err)
	require.Empty(t, results)

	results, err = f.svc.Search(f.ctx, "deploy source:local", SearchOpts{})
	require.NoError(t, err)
	require.NotEmpty(t, results)
}

// TestSearchCommonWordsSearchNothing guards the flood rule end to end.
func TestSearchCommonWordsSearchNothing(t *testing.T) {
	f := newFixture(t)
	now := time.Now()
	f.session(t, "s1", "Deploy notes", now)
	f.say(t, "s1", "m1", message.User, now, text("the deploy is done and it is fine"))

	q := ParseQuery("the and of", now)
	require.True(t, q.AllCommon)
	results, err := f.svc.Search(f.ctx, "the and of", SearchOpts{})
	require.NoError(t, err)
	require.Empty(t, results)
}

// TestSearchPagesWithOffset covers "show a short first page, with a way to see
// more".
func TestSearchPagesWithOffset(t *testing.T) {
	f := newFixture(t)
	now := time.Now()

	f.session(t, "s1", "Deploy notes", now)
	for i := 0; i < 6; i++ {
		f.say(t, "s1", fmt.Sprintf("m%d", i), message.User, now.Add(-time.Duration(i)*time.Minute),
			text(fmt.Sprintf("deploy run number %d finished", i)))
	}

	first, err := f.svc.Search(f.ctx, "deploy", SearchOpts{Limit: 3})
	require.NoError(t, err)
	require.Len(t, first, 3)

	second, err := f.svc.Search(f.ctx, "deploy", SearchOpts{Limit: 3, Offset: 3})
	require.NoError(t, err)
	require.Len(t, second, 3)

	firstIDs := make(map[string]struct{}, len(first))
	for _, r := range first {
		firstIDs[r.MessageID+r.Part] = struct{}{}
	}
	for _, r := range second {
		require.NotContains(t, firstIDs, r.MessageID+r.Part, "a page must not repeat an earlier hit")
	}
}

// TestNeedsReindexAfterTheIndexIsEmptied guards the migration path: the index
// table is rebuilt empty, and the app must notice it has to rebuild it.
func TestNeedsReindexAfterTheIndexIsEmptied(t *testing.T) {
	f := newFixture(t)
	now := time.Now()

	f.session(t, "s1", "Deploy notes", now)
	f.say(t, "s1", "m1", message.User, now, text("the deploy is done"))

	needs, err := f.svc.NeedsReindex(f.ctx)
	require.NoError(t, err)
	require.False(t, needs)

	_, err = f.db.ExecContext(f.ctx, "DELETE FROM messages_fts")
	require.NoError(t, err)

	needs, err = f.svc.NeedsReindex(f.ctx)
	require.NoError(t, err)
	require.True(t, needs)
}

func TestExtractSegmentsKeepsPartsApart(t *testing.T) {

	segments := ExtractSegments(message.Assistant, []message.ContentPart{
		message.TextContent{Text: "answer text"},
		message.TextContent{Text: "hidden text", Hidden: true},
		message.ReasoningContent{Thinking: "thinking text"},
		message.ToolCall{Name: "bash", Input: `{"command":"ls"}`},
		message.ToolResult{ToolCallID: "c1", Name: "bash", Content: "tool text"},
		message.ShellCommand{Command: "go test", Output: "ok"},
		message.TextContent{Text: "   "},
	})

	require.Equal(t, []Segment{
		{Part: PartAnswer, Text: "answer text"},
		{Part: PartReasoning, Text: "thinking text"},
		{Part: PartCommand, Text: `bash {"command":"ls"}`},
		{Part: PartOutput, Text: "tool text"},
		{Part: PartCommand, Text: "go test"},
		{Part: PartOutput, Text: "ok"},
	}, segments)
}
