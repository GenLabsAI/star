// Package backfill copies existing local Star sessions, messages and
// memory notes into the signed-in account once (GenLabsAI/star#52).
//
// Local sessions become account threads, their messages become thread
// events, every turn becomes an account run, and local memory notes
// become account memory notes. A folder without a git remote is copied
// too: threads and repo memory notes use a stable local/<hash>/threads
// key, because the account API requires host/owner/name project keys.
//
// Every copied item is recorded in the local account_backfill table, and
// the session-to-thread link is written to thread_sessions, the same
// table the live recorder uses. A second run therefore skips what was
// copied and creates no duplicate threads, messages, runs or notes.
// Local sessions, messages and note files are only read, never changed or
// deleted.
package backfill

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/crush/internal/db"
	"github.com/charmbracelet/crush/internal/memory"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/session"
	"github.com/charmbracelet/crush/internal/threads"
)

const (
	recordSession = "session"
	recordMessage = "message"
	recordRun     = "run"
	recordMemory  = "memory"

	runStateCreated = "created"
	runStateDone    = "done"

	// batchLimit is the API's largest append batch.
	batchLimit = 500
	// transcriptWindow is the API's newest-event window, used to learn
	// which message ids an existing live thread already holds.
	transcriptWindow = 500
	// maxTitleLength keeps a title taken from the first user message short.
	maxTitleLength = 80
)

// Options are the inputs for one backfill run.
type Options struct {
	// DataDir is the project's Star data directory that holds crush.db and
	// the local knowledge notes.
	DataDir string
	// ProjectDir is the workspace folder. It may have no git remote.
	ProjectDir string
	// Machine is the name recorded on each copied run.
	Machine string
	// DryRun counts what would be copied without any network write.
	DryRun bool
	// Threads is the account thread client. It is needed for a real run.
	Threads *threads.Client
	// Memory is the account memory client. It is needed for a real run
	// when there are notes to copy.
	Memory *memory.RemoteClient
}

// Counts is what the local store holds and what still needs copying.
type Counts struct {
	Sessions        int `json:"sessions"`
	SessionsToCopy  int `json:"sessions_to_copy"`
	SessionsAlready int `json:"sessions_already"`
	Messages        int `json:"messages"`
	MessagesToCopy  int `json:"messages_to_copy"`
	MessagesAlready int `json:"messages_already"`
	Turns           int `json:"turns"`
	TurnsToCopy     int `json:"turns_to_copy"`
	TurnsAlready    int `json:"turns_already"`
	Notes           int `json:"notes"`
	NotesToCopy     int `json:"notes_to_copy"`
	NotesAlready    int `json:"notes_already"`
}

// Result reports what one run saw and copied.
type Result struct {
	DryRun bool `json:"dry_run"`
	Counts
	CopiedSessions int `json:"copied_sessions"`
	CopiedMessages int `json:"copied_messages"`
	CopiedRuns     int `json:"copied_runs"`
	CopiedNotes    int `json:"copied_notes"`
}

type record struct {
	AccountID string
	Detail    string
}

type threadCursor struct {
	ThreadID     string
	ProjectKey   string
	Source       string
	LastSequence int64
}

type recordStore struct {
	conn    *sql.DB
	records map[string]record
	cursors map[string]threadCursor
}

func recordKey(kind, localID string) string { return kind + "\x00" + localID }

func newRecordStore(ctx context.Context, conn *sql.DB) (*recordStore, error) {
	store := &recordStore{
		conn:    conn,
		records: map[string]record{},
		cursors: map[string]threadCursor{},
	}
	rows, err := conn.QueryContext(ctx, `SELECT kind, local_id, account_id, detail FROM account_backfill`)
	if err != nil {
		return nil, fmt.Errorf("Failed to read the backfill record: %w", err)
	}
	for rows.Next() {
		var kind, localID, accountID, detail string
		if err := rows.Scan(&kind, &localID, &accountID, &detail); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("Failed to read the backfill record: %w", err)
		}
		store.records[recordKey(kind, localID)] = record{AccountID: accountID, Detail: detail}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("Failed to read the backfill record: %w", err)
	}
	_ = rows.Close()

	threadRows, err := conn.QueryContext(ctx, `
		SELECT session_id, thread_id, project_key, source, last_sequence
		FROM thread_sessions`)
	if err != nil {
		return nil, fmt.Errorf("Failed to read the thread mapping: %w", err)
	}
	for threadRows.Next() {
		var sessionID string
		var cur threadCursor
		if err := threadRows.Scan(&sessionID, &cur.ThreadID, &cur.ProjectKey, &cur.Source, &cur.LastSequence); err != nil {
			_ = threadRows.Close()
			return nil, fmt.Errorf("Failed to read the thread mapping: %w", err)
		}
		if cur.ThreadID != "" {
			store.cursors[sessionID] = cur
		}
	}
	if err := threadRows.Err(); err != nil {
		_ = threadRows.Close()
		return nil, fmt.Errorf("Failed to read the thread mapping: %w", err)
	}
	_ = threadRows.Close()
	return store, nil
}

func (s *recordStore) get(kind, localID string) (record, bool) {
	r, ok := s.records[recordKey(kind, localID)]
	return r, ok
}

func (s *recordStore) has(kind, localID string) bool {
	_, ok := s.get(kind, localID)
	return ok
}

func (s *recordStore) put(ctx context.Context, kind, localID, accountID, detail string) error {
	_, err := s.conn.ExecContext(ctx, `
		INSERT INTO account_backfill (kind, local_id, account_id, detail, created_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(kind, local_id) DO UPDATE SET
			account_id = excluded.account_id,
			detail = excluded.detail`,
		kind, localID, accountID, detail, time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("Failed to save the backfill record: %w", err)
	}
	s.records[recordKey(kind, localID)] = record{AccountID: accountID, Detail: detail}
	return nil
}

func (s *recordStore) threadFor(sessionID string) (threadCursor, bool) {
	cur, ok := s.cursors[sessionID]
	return cur, ok
}

func (s *recordStore) saveThread(ctx context.Context, sessionID string, cur threadCursor) error {
	_, err := s.conn.ExecContext(ctx, `
		INSERT INTO thread_sessions (
			session_id, thread_id, project_key, source, last_sequence, updated_at
		) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			thread_id = excluded.thread_id,
			project_key = excluded.project_key,
			source = excluded.source,
			last_sequence = excluded.last_sequence,
			updated_at = excluded.updated_at`,
		sessionID, cur.ThreadID, cur.ProjectKey, cur.Source, cur.LastSequence, time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("Failed to save the thread mapping: %w", err)
	}
	s.cursors[sessionID] = cur
	return nil
}

type turn struct {
	firstID string
	msgs    []message.Message
}

// groupTurns splits the stored messages into agent turns: a new turn
// starts at each user prompt, or at the first message when none leads.
func groupTurns(msgs []message.Message) []turn {
	var turns []turn
	for _, msg := range msgs {
		starts := msg.Role == message.User && !msg.HasShellCommand() && len(msg.SubAgentReports()) == 0
		if len(turns) == 0 || starts {
			turns = append(turns, turn{firstID: msg.ID})
		}
		turns[len(turns)-1].msgs = append(turns[len(turns)-1].msgs, msg)
	}
	return turns
}

func runLocalID(sessionID, firstMessageID string) string {
	return sessionID + ":" + firstMessageID
}

func turnModel(msgs []message.Message) string {
	for _, msg := range msgs {
		if model := strings.TrimSpace(msg.Model); model != "" {
			return model
		}
	}
	for _, msg := range msgs {
		if model := strings.TrimSpace(msg.ModelName); model != "" {
			return model
		}
	}
	return ""
}

func sessionTitle(sess session.Session, msgs []message.Message) string {
	title := strings.Join(strings.Fields(strings.TrimSpace(sess.Title)), " ")
	if title != "" {
		return title
	}
	for _, msg := range msgs {
		if msg.Role != message.User {
			continue
		}
		text := strings.Join(strings.Fields(msg.Content().Text), " ")
		if text == "" {
			continue
		}
		if len(text) > maxTitleLength {
			text = strings.TrimSpace(text[:maxTitleLength-1]) + "…"
		}
		return text
	}
	return ""
}

// threadProjectKey returns the account thread key for a folder. With a
// git remote it is the same host/owner/name key the memory package uses.
// Without one, the API still requires a host/owner/name shape, so a
// stable local/<hash>/threads key is used.
func threadProjectKey(memoryProjectKey, projectDir string) string {
	if memoryProjectKey != "" && !strings.HasPrefix(memoryProjectKey, "local:") {
		return memoryProjectKey
	}
	abs, err := filepath.Abs(projectDir)
	if err != nil {
		abs = projectDir
	}
	sum := sha256.Sum256([]byte(abs))
	hash := hex.EncodeToString(sum[:8])
	return "local/" + hash + "/threads"
}

// Run copies the workspace's local sessions, messages and memory notes to
// the account. With Options.DryRun it only counts what would be copied
// and touches nothing local or remote.
func Run(ctx context.Context, conn *sql.DB, opts Options) (Result, error) {
	if conn == nil {
		return Result{}, errors.New("Backfill needs the local database")
	}
	if strings.TrimSpace(opts.ProjectDir) == "" {
		return Result{}, errors.New("Backfill needs a project folder")
	}
	store, err := newRecordStore(ctx, conn)
	if err != nil {
		return Result{}, err
	}
	result := Result{DryRun: opts.DryRun}

	stores := memory.NewStores(opts.ProjectDir, opts.DataDir)
	memProjectKey := stores.Identity().ProjectKey
	threadKey := threadProjectKey(memProjectKey, opts.ProjectDir)
	// The account memory API accepts only host/owner/name project keys,
	// so repo notes from a folder with no git remote use the same local
	// key as its threads instead of the machine-only local:<hash> key.
	repoNoteKey := memProjectKey
	if repoNoteKey == "" || strings.HasPrefix(repoNoteKey, "local:") {
		repoNoteKey = threadKey
	}

	sessionsSvc := session.NewService(db.New(conn), conn)
	messagesSvc := message.NewService(db.New(conn))
	sessions, err := sessionsSvc.List(ctx)
	if err != nil {
		return result, fmt.Errorf("Failed to read local sessions: %w", err)
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		if sessions[i].CreatedAt != sessions[j].CreatedAt {
			return sessions[i].CreatedAt < sessions[j].CreatedAt
		}
		return sessions[i].ID < sessions[j].ID
	})

	for _, sess := range sessions {
		msgs, err := messagesSvc.List(ctx, sess.ID)
		if err != nil {
			return result, fmt.Errorf("Failed to read messages for session %s: %w", sess.ID, err)
		}
		result.Sessions++
		result.Messages += len(msgs)

		cur, hasThread := store.threadFor(sess.ID)
		if !hasThread {
			if rec, ok := store.get(recordSession, sess.ID); ok && rec.AccountID != "" {
				cur = threadCursor{ThreadID: rec.AccountID, ProjectKey: threadKey, Source: "local"}
				hasThread = true
			}
		}
		if hasThread {
			result.SessionsAlready++
		} else {
			result.SessionsToCopy++
		}

		turns := groupTurns(msgs)
		result.Turns += len(turns)
		for _, msg := range msgs {
			if store.has(recordMessage, msg.ID) {
				result.MessagesAlready++
			} else {
				result.MessagesToCopy++
			}
		}
		for _, t := range turns {
			rec, ok := store.get(recordRun, runLocalID(sess.ID, t.firstID))
			if ok && rec.Detail == runStateDone {
				result.TurnsAlready++
			} else {
				result.TurnsToCopy++
			}
		}
		if opts.DryRun {
			continue
		}

		createdNow := false
		if !hasThread {
			if opts.Threads == nil {
				return result, errors.New("Account backfill needs a signed-in thread client")
			}
			title := sessionTitle(sess, msgs)
			thread, err := opts.Threads.CreateThread(ctx, threadKey, "local", title)
			if err != nil {
				return result, fmt.Errorf("Failed to create the account thread for session %s: %w", sess.ID, err)
			}
			projectKey := thread.ProjectKey
			if projectKey == "" {
				projectKey = threadKey
			}
			source := thread.Source
			if source == "" {
				source = "local"
			}
			cur = threadCursor{ThreadID: thread.ID, ProjectKey: projectKey, Source: source}
			// Save the link before copying any message, so a failure later
			// never makes the next run create a second thread.
			if err := store.saveThread(ctx, sess.ID, cur); err != nil {
				return result, err
			}
			if err := store.put(ctx, recordSession, sess.ID, thread.ID, projectKey); err != nil {
				return result, err
			}
			hasThread = true
			createdNow = true
			result.CopiedSessions++
		} else if !store.has(recordSession, sess.ID) {
			if err := store.put(ctx, recordSession, sess.ID, cur.ThreadID, cur.ProjectKey); err != nil {
				return result, err
			}
		}

		needMsgs := false
		for _, msg := range msgs {
			if !store.has(recordMessage, msg.ID) {
				needMsgs = true
				break
			}
		}
		needRuns := false
		for _, t := range turns {
			rec, ok := store.get(recordRun, runLocalID(sess.ID, t.firstID))
			if !ok || rec.Detail != runStateDone {
				needRuns = true
				break
			}
		}
		if !needMsgs && !needRuns {
			continue
		}

		if needMsgs && !createdNow {
			if opts.Threads == nil {
				return result, errors.New("Account backfill needs a signed-in thread client")
			}
			// An existing thread, e.g. one the live recorder created, may
			// already hold some of these messages. Read the newest window
			// so those messages are never appended twice.
			snapshot, err := opts.Threads.GetThread(ctx, cur.ThreadID, transcriptWindow)
			if err != nil {
				return result, fmt.Errorf("Failed to read the account thread for session %s: %w", sess.ID, err)
			}
			for _, event := range snapshot.Events {
				if event.Kind != threads.EventKindMessage {
					continue
				}
				var payload struct {
					MessageID string `json:"message_id"`
				}
				if err := json.Unmarshal(event.Payload, &payload); err != nil || payload.MessageID == "" {
					continue
				}
				if store.has(recordMessage, payload.MessageID) {
					continue
				}
				if err := store.put(ctx, recordMessage, payload.MessageID, cur.ThreadID, fmt.Sprintf("sequence=%d", event.Sequence)); err != nil {
					return result, err
				}
				if result.MessagesToCopy > 0 {
					result.MessagesToCopy--
				}
				result.MessagesAlready++
			}
			if snapshot.LastSequence > cur.LastSequence {
				cur.LastSequence = snapshot.LastSequence
				if err := store.saveThread(ctx, sess.ID, cur); err != nil {
					return result, err
				}
			}
		}

		for _, t := range turns {
			localRunID := runLocalID(sess.ID, t.firstID)
			runRec, runKnown := store.get(recordRun, localRunID)
			needsRunCreate := !runKnown
			needsRunDone := !runKnown || runRec.Detail != runStateDone

			missing := make([]message.Message, 0, len(t.msgs))
			for _, msg := range t.msgs {
				if store.has(recordMessage, msg.ID) {
					continue
				}
				missing = append(missing, msg)
			}
			if len(missing) == 0 && !needsRunCreate && !needsRunDone {
				continue
			}
			if opts.Threads == nil {
				return result, errors.New("Account backfill needs a signed-in thread client")
			}
			if needsRunCreate {
				minted, err := opts.Threads.CreateRun(ctx, cur.ThreadID, opts.Machine, turnModel(t.msgs))
				if err != nil {
					return result, fmt.Errorf("Failed to create the account run for session %s: %w", sess.ID, err)
				}
				runRec = record{AccountID: minted.Run.ID, Detail: runStateCreated}
				if err := store.put(ctx, recordRun, localRunID, runRec.AccountID, runRec.Detail); err != nil {
					return result, err
				}
				result.CopiedRuns++
			}
			if len(missing) > 0 {
				if err := appendMessages(ctx, opts.Threads, store, sess.ID, &cur, missing, &result); err != nil {
					return result, err
				}
			}
			if needsRunDone {
				if _, err := opts.Threads.PatchRun(ctx, runRec.AccountID, threads.RunDone); err != nil {
					return result, fmt.Errorf("Failed to finish the account run for session %s: %w", sess.ID, err)
				}
				runRec.Detail = runStateDone
				if err := store.put(ctx, recordRun, localRunID, runRec.AccountID, runRec.Detail); err != nil {
					return result, err
				}
			}
		}
	}

	for _, scope := range []memory.Scope{memory.ScopeRepo, memory.ScopeGlobal} {
		docs, err := stores.Documents(scope)
		if err != nil {
			return result, fmt.Errorf("Failed to read local memory notes: %w", err)
		}
		for _, doc := range docs {
			result.Notes++
			keyProject := repoNoteKey
			if scope == memory.ScopeGlobal {
				keyProject = ""
			}
			localID := string(scope) + "/" + keyProject + "/" + doc.Name
			if store.has(recordMemory, localID) {
				result.NotesAlready++
				continue
			}
			result.NotesToCopy++
			if opts.DryRun {
				continue
			}
			if opts.Memory == nil {
				return result, errors.New("Account backfill needs a signed-in memory client")
			}
			res, err := opts.Memory.Put(ctx, doc.Name, scope, keyProject, doc.Body, "create", 0)
			if err != nil {
				var conflict *memory.ConflictError
				if errors.As(err, &conflict) && conflict.Reason == "exists" {
					detail := "exists"
					if conflict.Current != nil {
						detail = strconv.Itoa(conflict.Current.Version)
					}
					if rerr := store.put(ctx, recordMemory, localID, doc.Name, detail); rerr != nil {
						return result, rerr
					}
					continue
				}
				return result, fmt.Errorf("Failed to copy memory note %q: %w", doc.Name, err)
			}
			if err := store.put(ctx, recordMemory, localID, res.Name, strconv.Itoa(res.Version)); err != nil {
				return result, err
			}
			result.CopiedNotes++
		}
	}
	return result, nil
}

func appendMessages(ctx context.Context, client *threads.Client, store *recordStore, sessionID string, cur *threadCursor, msgs []message.Message, result *Result) error {
	for start := 0; start < len(msgs); start += batchLimit {
		end := start + batchLimit
		if end > len(msgs) {
			end = len(msgs)
		}
		batchMsgs := msgs[start:end]
		attempts := 0
		for {
			attempts++
			batch := make([]threads.OutgoingEvent, len(batchMsgs))
			for i, msg := range batchMsgs {
				payload, _ := threads.FitPayload(threads.MessagePayload(msg))
				batch[i] = threads.OutgoingEvent{
					Sequence: cur.LastSequence + int64(i) + 1,
					Kind:     threads.EventKindMessage,
					Payload:  payload,
				}
			}
			res, err := client.AppendEvents(ctx, cur.ThreadID, batch)
			if err == nil {
				firstSeq := res.LastSequence - int64(len(batchMsgs)) + 1
				cur.LastSequence = res.LastSequence
				if err := store.saveThread(ctx, sessionID, *cur); err != nil {
					return err
				}
				for i, msg := range batchMsgs {
					detail := fmt.Sprintf("sequence=%d", firstSeq+int64(i))
					if err := store.put(ctx, recordMessage, msg.ID, cur.ThreadID, detail); err != nil {
						return err
					}
				}
				result.CopiedMessages += len(batchMsgs)
				break
			}
			var stale *threads.StaleError
			if !errors.As(err, &stale) || attempts >= 2 {
				return fmt.Errorf("Failed to append messages for session %s: %w", sessionID, err)
			}
			cur.LastSequence = stale.LastSequence
			if err := store.saveThread(ctx, sessionID, *cur); err != nil {
				return err
			}
		}
	}
	return nil
}
