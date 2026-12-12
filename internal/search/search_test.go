package search

import (
	"context"
	"testing"
	"time"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/stretchr/testify/require"
)

func TestIndexAndSearchAcrossSessions(t *testing.T) {
	t.Cleanup(db.ResetPool)

	dataDir := t.TempDir()
	conn, err := db.Connect(context.Background(), dataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(dataDir) })
	require.NoError(t, db.MigrationWarning(dataDir))

	ctx := context.Background()
	now := time.Now().Unix()
	_, err = conn.ExecContext(ctx, `
		INSERT INTO sessions (
			id, title, message_count, prompt_tokens, completion_tokens,
			cost, updated_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, "s1", "Migration work", 0, 0, 0, 0, now, now)
	require.NoError(t, err)

	svc := NewService(conn, nil)
	msg := message.Message{
		ID:        "m1",
		SessionID: "s1",
		Role:      message.User,
		Parts: []message.ContentPart{
			message.TextContent{Text: "The migration happy path and search index are working."},
		},
	}

	require.NoError(t, svc.Index(ctx, msg))
	require.NoError(t, svc.Index(ctx, msg), "reindexing the same message must be idempotent")

	var count int
	require.NoError(t, conn.QueryRowContext(ctx,
		`SELECT count(*) FROM messages_fts WHERE message_id = ?`, msg.ID,
	).Scan(&count))
	require.Equal(t, 1, count)

	results, err := svc.Search(ctx, "migration", SearchOpts{})
	require.NoError(t, err)
	require.Len(t, results, 2, "the session title and the message both match")

	title := results[0]
	require.Equal(t, KindSession, title.Kind)
	require.Equal(t, SourceLocal, title.Source)
	require.Equal(t, "s1", title.SessionID)
	require.Equal(t, "Migration work", title.SessionTitle)
	require.Equal(t, now, title.Time)
	require.Contains(t, title.Snippet, "{{Migration}}")

	hit := results[1]
	require.Equal(t, KindMessage, hit.Kind)
	require.Equal(t, SourceLocal, hit.Source)
	require.Equal(t, msg.ID, hit.MessageID)
	require.Equal(t, "s1", hit.SessionID)
	require.Equal(t, "Migration work", hit.SessionTitle)
	require.Contains(t, hit.Snippet, "migration")

	results, err = svc.Search(ctx, "happy", SearchOpts{SessionID: "s2"})
	require.NoError(t, err)
	require.Empty(t, results, "session filtering must exclude other sessions")

	require.NoError(t, svc.Remove(ctx, msg.ID))
	results, err = svc.Search(ctx, "happy", SearchOpts{})
	require.NoError(t, err)
	require.Empty(t, results)
}

// TestSearchFindsTitlesWithoutMessages covers a session that matches by title
// only: the hit carries the session's last-update time and the title as its
// excerpt, so a user can pick it without opening anything.
func TestSearchFindsTitlesWithoutMessages(t *testing.T) {
	t.Cleanup(db.ResetPool)

	dataDir := t.TempDir()
	conn, err := db.Connect(context.Background(), dataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(dataDir) })

	ctx := context.Background()
	created := time.Now().Add(-48 * time.Hour).Unix()
	updated := time.Now().Add(-time.Hour).Unix()
	_, err = conn.ExecContext(ctx, `
		INSERT INTO sessions (
			id, title, message_count, prompt_tokens, completion_tokens,
			cost, updated_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, "s2", "Deploy checklist for Friday", 0, 0, 0, 0, updated, created)
	require.NoError(t, err)

	svc := NewService(conn, nil)
	results, err := svc.Search(ctx, "checklist", SearchOpts{})
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, KindSession, results[0].Kind)
	require.Equal(t, updated, results[0].Time, "a title hit is timed by the session's last update")
	require.Empty(t, results[0].MessageID)
	require.Equal(t, "Deploy {{checklist}} for Friday", results[0].Snippet)

	// The session's own ID scopes a search to its messages, so a title hit
	// must not leak into a scoped search.
	results, err = svc.Search(ctx, "checklist", SearchOpts{SessionID: "s2"})
	require.NoError(t, err)
	require.Empty(t, results)
}

// TestSearchTitleHitsDoNotCrowdOutMessages guards the split: a query that
// matches many titles still returns message hits, which are the reason the
// search exists.
func TestSearchTitleHitsDoNotCrowdOutMessages(t *testing.T) {
	t.Cleanup(db.ResetPool)

	dataDir := t.TempDir()
	conn, err := db.Connect(context.Background(), dataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(dataDir) })

	ctx := context.Background()
	now := time.Now().Unix()
	for i := 0; i < 20; i++ {
		_, err = conn.ExecContext(ctx, `
			INSERT INTO sessions (
				id, title, message_count, prompt_tokens, completion_tokens,
				cost, updated_at, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		`, "title-"+string(rune('a'+i)), "billing bug "+string(rune('a'+i)), 0, 0, 0, 0, now, now)
		require.NoError(t, err)
	}
	_, err = conn.ExecContext(ctx, `
		INSERT INTO sessions (
			id, title, message_count, prompt_tokens, completion_tokens,
			cost, updated_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, "msg-session", "Unrelated notes", 0, 0, 0, 0, now, now)
	require.NoError(t, err)

	svc := NewService(conn, nil)
	require.NoError(t, svc.Index(ctx, message.Message{
		ID:        "m-billing",
		SessionID: "msg-session",
		Role:      message.User,
		Parts:     []message.ContentPart{message.TextContent{Text: "The billing bug is a rounding error."}},
	}))

	results, err := svc.Search(ctx, "billing", SearchOpts{Limit: 8})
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
	t.Cleanup(db.ResetPool)

	dataDir := t.TempDir()
	conn, err := db.Connect(context.Background(), dataDir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Release(dataDir) })

	ctx := context.Background()
	now := time.Now().Unix()
	_, err = conn.ExecContext(ctx, `
		INSERT INTO sessions (
			id, title, message_count, prompt_tokens, completion_tokens,
			cost, updated_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, "s1", "Migration work", 0, 0, 0, 0, now, now)
	require.NoError(t, err)

	svc := NewService(conn, nil)
	msg := message.Message{
		ID:        "m1",
		SessionID: "s1",
		Role:      message.User,
		Parts: []message.ContentPart{
			message.TextContent{Text: `The migration "happy path" handles [brackets] and (parens) too.`},
		},
	}
	require.NoError(t, svc.Index(ctx, msg))

	for _, query := range []string{
		`[brackets]`,
		`migration "happy`,
		`"happy path"`,
		`(parens)`,
		`migration AND`,
		`*`,
		`foo"bar`,
		`NEAR(migration brackets)`,
	} {
		_, err := svc.Search(ctx, query, SearchOpts{})
		require.NoError(t, err, "query %q must not fail", query)
	}

	results, err := svc.Search(ctx, `[brackets]`, SearchOpts{})
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, msg.ID, results[0].MessageID)

	results, err = svc.Search(ctx, `MIGRATION`, SearchOpts{})
	require.NoError(t, err)
	require.Len(t, results, 2, "queries stay case-insensitive for titles and messages")
	require.Equal(t, KindSession, results[0].Kind)
	require.Equal(t, msg.ID, results[1].MessageID)

	results, err = svc.Search(ctx, `[]`, SearchOpts{})
	require.NoError(t, err)
	require.Empty(t, results, "a query with no searchable characters matches nothing")
}
