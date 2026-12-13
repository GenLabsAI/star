package search

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/crush/internal/message"
)

// Kinds of hit a search returns.
const (
	// KindSession is a hit on a session's title: the whole session matches.
	KindSession = "session"
	// KindMessage is a hit on the text of one part of one message.
	KindMessage = "message"
)

// Search result limits. A short list of good hits is the point; a caller that
// wants to page asks for more.
const (
	// defaultResultLimit is used when a caller asks for none.
	defaultResultLimit = 40
	// maxResultLimit caps one search, so a common word cannot make the
	// ranking walk an unbounded number of rows.
	maxResultLimit = 200
	// minCandidatePool is the smallest pool ranked for one query. Ranking
	// drops weak hits, so the pool must be wider than the answer.
	minCandidatePool = 60
	// titleCandidateLimit caps how many session titles enter the ranking.
	titleCandidateLimit = 40
	// thinPool is the pool size below which a broader pass runs as well.
	thinPool = 6
)

// Result represents a search match.
type Result struct {
	SessionID    string
	SessionTitle string
	MessageID    string
	Role         string
	// Kind says what matched: a session title or a message part.
	Kind string
	// Part says where in the session the match is: the title, the user's
	// message, the agent's answer, a command, tool output or thinking.
	Part string
	// PartLabel is [PartLabel] of Part, so every surface prints the same
	// words for it.
	PartLabel string
	// Source says where the hit lives. Only [SourceLocal] exists today.
	Source string
	// Project is the project the hit belongs to, when the search covered
	// more than one. Callers doing that set it.
	Project string
	// Snippet is one line of context around the match, with the matched
	// words wrapped in `{{` and `}}`. For a title hit it is the title.
	Snippet string
	// Rank is the relevance score. Higher is better, and the order of a
	// result list is this score, then time.
	Rank float64
	// Time is when the hit happened, in Unix seconds: the message's creation
	// time, or the session's last update for a title hit.
	Time int64
}

// SearchOpts contains filtering and pagination options for a search.
type SearchOpts struct {
	SessionID string
	Roles     []string
	// Limit is the most hits to return. Zero uses a sensible default.
	Limit int
	// Offset skips that many of the best hits, for paging.
	Offset int
	// Since keeps hits newer than this Unix second. A `since:` word in the
	// query narrows this further.
	Since int64
	// Sources limits the search to local or cloud sessions. Empty means
	// local, which is all that exists today.
	Sources []string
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

// matchMode says how strict the full-text pass is.
type matchMode int

const (
	// matchAll requires every query word: the precise pass.
	matchAll matchMode = iota
	// matchAny accepts any query word: the "some of the words" pass.
	matchAny
	// matchLoose matches only the beginning of each word: the last thing
	// tried, so a typo in the middle still finds something.
	matchLoose
)

// matchExpression turns query words into an FTS5 MATCH expression.
//
// FTS5 reads quotes, brackets, parentheses, asterisks, colons and keywords
// such as AND and OR as syntax, so every word is quoted as literal text
// (embedded quotes are doubled, FTS5's escape). Each word gets a prefix
// marker, so the list narrows while the last word is still being typed:
// "migra deplo" finds the deploy notes about migrations.
func matchExpression(terms []string, mode matchMode) string {
	if len(terms) == 0 {
		return ""
	}
	quoted := make([]string, 0, len(terms))
	for _, term := range terms {
		if mode == matchLoose {
			term = firstRunes(term, 4)
		}
		quoted = append(quoted, `"`+strings.ReplaceAll(term, `"`, `""`)+`"*`)
	}
	joiner := " AND "
	if mode != matchAll {
		joiner = " OR "
	}
	return strings.Join(quoted, joiner)
}

// firstRunes returns the first n runes of s.
func firstRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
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

// Search finds the sessions that match a query, best match first.
//
// It runs a precise pass (every word), and only when that is thin a broader
// pass (any word), and only when that is empty a loose pass (the start of each
// word). The candidates from those passes are ranked together by [Rank], which
// drops weak hits, so "some of the words" never floods the list.
func (s *service) Search(ctx context.Context, query string, opts SearchOpts) ([]Result, error) {
	now := time.Now()
	q := ParseQuery(query, now)
	if opts.Since > q.Since {
		q.Since = opts.Since
	}
	if len(opts.Sources) > 0 && q.Sources == nil {
		q.Sources = opts.Sources
	}
	if q.Empty() || !q.WantsLocal() {
		return nil, nil
	}
	if opts.Limit <= 0 {
		opts.Limit = defaultResultLimit
	}
	if opts.Limit > maxResultLimit {
		opts.Limit = maxResultLimit
	}
	if opts.Offset < 0 {
		opts.Offset = 0
	}

	pool := max(opts.Limit*3, minCandidatePool)
	pool = min(pool, maxResultLimit*2)

	candidates, err := s.candidates(ctx, q, opts, pool)
	if err != nil {
		return nil, err
	}

	results := CollapseTitles(Rank(q, candidates, now))
	// A quarter of the list at most is session titles, so a common word in
	// many titles cannot crowd out the messages the search exists to find.
	results = CapTitles(results, max(1, opts.Limit/4))
	if opts.Offset > 0 {
		if opts.Offset >= len(results) {
			return nil, nil
		}
		results = results[opts.Offset:]
	}
	if len(results) > opts.Limit {
		results = results[:opts.Limit]
	}
	return results, nil
}

// candidates gathers the possible hits for a query: session titles, then the
// indexed message parts, widening only while the pool is thin.
func (s *service) candidates(ctx context.Context, q Query, opts SearchOpts, pool int) ([]Candidate, error) {
	titles, err := s.searchTitles(ctx, q, opts)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]struct{}, pool)
	candidates := make([]Candidate, 0, pool+len(titles))
	add := func(found []Candidate) {
		for _, c := range found {
			key := c.SessionID + "\x00" + c.MessageID + "\x00" + c.Part
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			candidates = append(candidates, c)
		}
	}
	add(titles)

	passes := []matchMode{matchAll}
	// Any word is only worth a pass when the precise one is thin, and the
	// loose pass only when nothing at all was found.
	passes = append(passes, matchAny)
	if len(q.Terms) == 1 && len([]rune(q.Terms[0])) >= 5 {
		passes = append(passes, matchLoose)
	}

	for i, mode := range passes {
		if i > 0 && len(candidates) >= thinPool {
			break
		}
		found, err := s.searchMessages(ctx, q, opts, mode, pool)
		if err != nil {
			return nil, err
		}
		add(found)
	}
	return candidates, nil
}

// searchTitles matches any query word against a session's title. SQLite's LIKE
// is case-insensitive for ASCII, and sessions are few compared with messages,
// so this stays a small scan next to the indexed message search. The ranking
// decides which title hits are good enough to show.
func (s *service) searchTitles(ctx context.Context, q Query, opts SearchOpts) ([]Candidate, error) {
	if opts.SessionID != "" || len(q.Terms) == 0 {
		return nil, nil
	}

	var b strings.Builder
	b.WriteString(`SELECT id, COALESCE(title, ''), updated_at FROM sessions WHERE (`)
	args := make([]any, 0, len(q.Terms)+2)
	for i, term := range q.Terms {
		if i > 0 {
			b.WriteString(" OR ")
		}
		b.WriteString(`title LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeLike(term)+"%")
	}
	b.WriteString(")")
	if q.Since > 0 {
		b.WriteString(" AND updated_at >= ?")
		args = append(args, q.Since)
	}
	b.WriteString(" ORDER BY updated_at DESC LIMIT ?")
	args = append(args, titleCandidateLimit)

	rows, err := s.db.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("search titles: %w", err)
	}
	defer rows.Close()

	var candidates []Candidate
	for rows.Next() {
		c := Candidate{Part: PartTitle}
		if err := rows.Scan(&c.SessionID, &c.SessionTitle, &c.Time); err != nil {
			return nil, fmt.Errorf("scan title row: %w", err)
		}
		c.Text = c.SessionTitle
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("title rows err: %w", err)
	}
	return candidates, nil
}

// searchMessages runs one indexed FTS5 pass. The message time is read from the
// messages table so each hit carries when it was said.
func (s *service) searchMessages(ctx context.Context, q Query, opts SearchOpts, mode matchMode, limit int) ([]Candidate, error) {
	match := matchExpression(q.Terms, mode)
	if match == "" {
		return nil, nil
	}

	var b strings.Builder
	b.WriteString(`
		SELECT
			mf.session_id,
			COALESCE((SELECT title FROM sessions WHERE id = mf.session_id), '') AS session_title,
			mf.message_id,
			mf.role,
			mf.part,
			mf.content,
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
	if q.Since > 0 {
		b.WriteString(" AND COALESCE((SELECT created_at FROM messages WHERE id = mf.message_id), 0) >= ?")
		args = append(args, q.Since)
	}
	b.WriteString(" ORDER BY bm25(messages_fts) LIMIT ?")
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, b.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("search query: %w", err)
	}
	defer rows.Close()

	var candidates []Candidate
	for rows.Next() {
		c := Candidate{}
		if err := rows.Scan(&c.SessionID, &c.SessionTitle, &c.MessageID, &c.Role, &c.Part, &c.Text, &c.Time); err != nil {
			return nil, fmt.Errorf("scan row: %w", err)
		}
		if c.Part == "" {
			c.Part = PartFieldForRole(c.Role)
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows err: %w", err)
	}
	return candidates, nil
}

// PartFieldForRole names the part of an indexed row that predates the part
// column, so an old index still labels its hits sensibly.
func PartFieldForRole(role string) string {
	switch role {
	case "user":
		return PartMessage
	case "assistant":
		return PartAnswer
	case "tool":
		return PartOutput
	}
	return PartAnswer
}

// Index stores one message's parts in the search index. One row per part keeps
// the hit's label exact and lets ranking weigh a sentence differently from a
// page of tool output.
func (s *service) Index(ctx context.Context, msg message.Message) error {
	segments := ExtractSegments(msg.Role, msg.Parts)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin search index transaction: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck

	if _, err := tx.ExecContext(ctx, "DELETE FROM messages_fts WHERE message_id = ?", msg.ID); err != nil {
		return fmt.Errorf("remove old search index entry: %w", err)
	}
	for _, segment := range segments {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO messages_fts (message_id, session_id, role, part, content)
			VALUES (?, ?, ?, ?, ?)
		`, msg.ID, msg.SessionID, string(msg.Role), segment.Part, segment.Text); err != nil {
			return fmt.Errorf("insert search index entry: %w", err)
		}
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
