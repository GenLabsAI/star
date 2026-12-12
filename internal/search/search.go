package search

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/charmbracelet/crush/internal/message"
)

// Kinds of hit a search returns.
const (
	// KindSession is a hit on a session's title: the whole session matches.
	KindSession = "session"
	// KindMessage is a hit on the text of one message.
	KindMessage = "message"
)

// SourceLocal marks a hit that came from this machine's database. Cloud
// sessions from this machine run their turns into the same database, so they
// are local hits too. Hits from the account's other cloud sessions would carry
// a cloud source, but the account API has no route that searches them yet; see
// cloud.SearchSessions.
const SourceLocal = "local"

// Result represents a search match.
type Result struct {
	SessionID    string
	SessionTitle string
	MessageID    string
	Role         string
	// Kind says what matched: a session title or a message's text.
	Kind string
	// Source says where the hit lives. Only [SourceLocal] exists today.
	Source string
	// Snippet is one line of context around the match, with the matched
	// words wrapped in `{{` and `}}`. For a title hit it is the title.
	Snippet string
	Rank    float64
	// Time is when the hit happened, in Unix seconds: the message's creation
	// time, or the session's last update for a title hit.
	Time int64
}

// SearchOpts contains filtering and pagination options for a search.
type SearchOpts struct {
	SessionID string
	Roles     []string
	Limit     int
	Offset    int
}

// Service provides cross-session message and title search.
type Service interface {
	Search(ctx context.Context, query string, opts SearchOpts) ([]Result, error)
	Index(ctx context.Context, msg message.Message) error
	Remove(ctx context.Context, messageID string) error
	Reindex(ctx context.Context, progress func(done, total int)) error
	NeedsReindex(ctx context.Context) (bool, error)
}

type service struct {
	db       *sql.DB
	messages message.Service
}

// NewService creates a new search service.
func NewService(db *sql.DB, messages message.Service) Service {
	return &service{
		db:       db,
		messages: messages,
	}
}

// searchableTerms splits a query into the words that carry searchable
// characters. Words made only of punctuation carry no tokens and are dropped.
func searchableTerms(query string) []string {
	terms := make([]string, 0, len(query))
	for _, term := range strings.Fields(query) {
		if !hasSearchableRune(term) {
			continue
		}
		terms = append(terms, term)
	}
	return terms
}

// matchQuery converts a raw user query into an FTS5 MATCH expression.
//
// FTS5 reads characters such as quotes, brackets, parentheses, asterisks
// and colons, and keywords such as AND, OR and NOT, as query syntax. Passing
// the raw query through makes anything containing them fail outright with a
// syntax error, so every whitespace-separated term is quoted as literal text
// (embedded quotes are doubled, FTS5's escape) and the terms are joined with
// AND so adding words narrows the results.
//
// Terms without any letters or numbers carry no searchable tokens and are
// dropped; a query made only of punctuation searches for nothing.
func matchQuery(query string) string {
	terms := searchableTerms(query)
	quoted := make([]string, len(terms))
	for i, term := range terms {
		quoted[i] = `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
	}
	return strings.Join(quoted, " AND ")
}

// hasSearchableRune reports whether s contains a rune the FTS5 tokenizer
// keeps, i.e. a letter or a number.
func hasSearchableRune(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return true
		}
	}
	return false
}

// escapeLike makes a term literal inside a LIKE pattern.
func escapeLike(term string) string {
	term = strings.ReplaceAll(term, `\`, `\\`)
	term = strings.ReplaceAll(term, "%", `\%`)
	return strings.ReplaceAll(term, "_", `\_`)
}

// Search finds sessions whose title matches, then messages whose text
// matches. Title hits come first because they point at the session itself;
// they are capped so a common word in titles cannot crowd out message hits.
func (s *service) Search(ctx context.Context, query string, opts SearchOpts) ([]Result, error) {
	match := matchQuery(query)
	if match == "" {
		return nil, nil
	}
	if opts.Limit <= 0 {
		opts.Limit = 50
	}
	if opts.Limit > 200 {
		opts.Limit = 200
	}
	if opts.Offset < 0 {
		opts.Offset = 0
	}

	titleCap := max(1, opts.Limit/4)
	if opts.SessionID == "" {
		titles, err := s.searchTitles(ctx, query, titleCap)
		if err != nil {
			return nil, err
		}
		results := titles
		msgOpts := opts
		msgOpts.Limit = opts.Limit - len(titles)
		if msgOpts.Limit <= 0 {
			return results, nil
		}
		messages, err := s.searchMessages(ctx, match, msgOpts)
		if err != nil {
			return nil, err
		}
		return append(results, messages...), nil
	}

	return s.searchMessages(ctx, match, opts)
}

// searchTitles matches every word of the query against a session's title.
// SQLite's LIKE is case-insensitive for ASCII, and sessions are few compared
// with messages, so this stays a small scan next to the indexed message
// search.
func (s *service) searchTitles(ctx context.Context, query string, limit int) ([]Result, error) {
	terms := searchableTerms(query)
	if len(terms) == 0 || limit <= 0 {
		return nil, nil
	}

	var b strings.Builder
	b.WriteString(`SELECT id, COALESCE(title, ''), updated_at FROM sessions WHERE 1=1`)
	args := make([]any, 0, len(terms)+1)
	for _, term := range terms {
		b.WriteString(` AND title LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(term)+"%")
	}
	b.WriteString(` ORDER BY updated_at DESC LIMIT ?`)
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("search titles: %w", err)
	}
	defer rows.Close()

	var results []Result
	for rows.Next() {
		r := Result{Kind: KindSession, Source: SourceLocal}
		if err := rows.Scan(&r.SessionID, &r.SessionTitle, &r.Time); err != nil {
			return nil, fmt.Errorf("scan title row: %w", err)
		}
		r.Snippet = s.highlightTitle(r.SessionTitle, terms)
		results = append(results, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("title rows err: %w", err)
	}
	return results, nil
}

// highlightTitle wraps the query words in a title with the same `{{` `}}`
// markers message snippets use, so every result renders alike.
func (s *service) highlightTitle(title string, terms []string) string {
	if title == "" || len(terms) == 0 {
		return title
	}
	quoted := make([]string, len(terms))
	for i, term := range terms {
		quoted[i] = regexp.QuoteMeta(term)
	}
	re := regexp.MustCompile(`(?i)(` + strings.Join(quoted, "|") + `)`)
	return re.ReplaceAllString(title, "{{$1}}")
}

// searchMessages runs the indexed FTS5 query. The message time is read from
// the messages table so each hit carries when it was said.
func (s *service) searchMessages(ctx context.Context, match string, opts SearchOpts) ([]Result, error) {
	var b strings.Builder
	b.WriteString(`
		SELECT
			mf.session_id,
			COALESCE((SELECT title FROM sessions WHERE id = mf.session_id), '') AS session_title,
			mf.message_id,
			mf.role,
			snippet(messages_fts, 0, '{{', '}}', '…', 48) AS snippet,
			bm25(messages_fts) AS rank,
			COALESCE((SELECT created_at FROM messages WHERE id = mf.message_id), 0) AS created_at
		FROM messages_fts mf
		WHERE messages_fts MATCH ?`)
	args := []any{match}

	if opts.SessionID != "" {
		b.WriteString(" AND mf.session_id = ?")
		args = append(args, opts.SessionID)
	}
	if len(opts.Roles) > 0 {
		b.WriteString(" AND mf.role IN (")
		for i, role := range opts.Roles {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteByte('?')
			args = append(args, role)
		}
		b.WriteByte(')')
	}
	b.WriteString(" ORDER BY rank LIMIT ? OFFSET ?")
	args = append(args, opts.Limit, opts.Offset)

	rows, err := s.db.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("search query: %w", err)
	}
	defer rows.Close()

	var results []Result
	for rows.Next() {
		r := Result{Kind: KindMessage, Source: SourceLocal}
		var title sql.NullString
		if err := rows.Scan(&r.SessionID, &title, &r.MessageID, &r.Role, &r.Snippet, &r.Rank, &r.Time); err != nil {
			return nil, fmt.Errorf("scan row: %w", err)
		}
		r.SessionTitle = title.String
		results = append(results, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows err: %w", err)
	}

	return results, nil
}

func (s *service) Index(ctx context.Context, msg message.Message) error {
	text := strings.TrimSpace(ExtractSearchableText(msg.Parts))

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin search index transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	if _, err := tx.ExecContext(ctx, "DELETE FROM messages_fts WHERE message_id = ?", msg.ID); err != nil {
		return fmt.Errorf("remove old search index entry: %w", err)
	}
	if text == "" {
		return tx.Commit()
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO messages_fts (message_id, session_id, role, content)
		VALUES (?, ?, ?, ?)
	`, msg.ID, msg.SessionID, string(msg.Role), text); err != nil {
		return fmt.Errorf("insert search index entry: %w", err)
	}

	return tx.Commit()
}

func (s *service) Remove(ctx context.Context, messageID string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM messages_fts WHERE message_id = ?", messageID)
	return err
}

func (s *service) NeedsReindex(ctx context.Context) (bool, error) {
	var msgCount, ftsCount int

	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM messages").Scan(&msgCount); err != nil {
		return false, fmt.Errorf("count messages: %w", err)
	}
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM messages_fts").Scan(&ftsCount); err != nil {
		return false, fmt.Errorf("count messages_fts: %w", err)
	}

	return msgCount > 0 && ftsCount == 0, nil
}

func (s *service) Reindex(ctx context.Context, progress func(done, total int)) error {
	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM messages").Scan(&total); err != nil {
		return fmt.Errorf("count messages: %w", err)
	}

	msgs, err := s.messages.ListAllMessages(ctx)
	if err != nil {
		return fmt.Errorf("list all messages: %w", err)
	}

	if _, err := s.db.ExecContext(ctx, "DELETE FROM messages_fts"); err != nil {
		return fmt.Errorf("clear search index: %w", err)
	}

	done := 0
	for _, msg := range msgs {
		if err := s.Index(ctx, msg); err != nil {
			return fmt.Errorf("index message %s: %w", msg.ID, err)
		}
		done++
		if progress != nil && done%10 == 0 {
			progress(done, total)
		}
	}
	if progress != nil {
		progress(total, total)
	}

	return nil
}
