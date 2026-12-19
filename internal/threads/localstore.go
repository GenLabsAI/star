package threads

// Durable local state for the recorder: the session-to-thread mapping and
// the unsent event queue live in Star's SQLite database. To restore the
// database and sending order of the events come back in row order.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// localStore reads and writes thread_sessions and thread_outbox.
type localStore struct {
	conn *sql.DB
}

// newLocalStore returns nil when no connection is given, so the recorder
// keeps its old file cursor for tests and callers without a database.
func newLocalStore(conn *sql.DB) *localStore {
	if conn == nil {
		return nil
	}
	return &localStore{conn: conn}
}

func (s *localStore) readThread(sessionID string) (index, bool) {
	var stored index
	err := s.conn.QueryRowContext(context.Background(), `
		SELECT thread_id, project_key, source, last_sequence
		FROM thread_sessions
		WHERE session_id = ?`, sessionID,
	).Scan(&stored.ThreadID, &stored.ProjectKey, &stored.Source, &stored.LastSequence)
	if err != nil || stored.ThreadID == "" {
		return index{}, false
	}
	return stored, true
}

func (s *localStore) writeThread(sessionID string, stored index) error {
	_, err := s.conn.ExecContext(context.Background(), `
		INSERT INTO thread_sessions (
			session_id, thread_id, project_key, source, last_sequence, updated_at
		) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			thread_id = excluded.thread_id,
			project_key = excluded.project_key,
			source = excluded.source,
			last_sequence = excluded.last_sequence,
			updated_at = excluded.updated_at`,
		sessionID, stored.ThreadID, stored.ProjectKey, stored.Source, stored.LastSequence, time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("Failed to save the thread cursor: %w", err)
	}
	return nil
}

func (s *localStore) deleteThread(sessionID string) error {
	if _, err := s.conn.ExecContext(context.Background(),
		`DELETE FROM thread_sessions WHERE session_id = ?`, sessionID); err != nil {
		return fmt.Errorf("Failed to delete the thread cursor: %w", err)
	}
	return nil
}

func (s *localStore) sessionForThread(threadID string) string {
	var sessionID string
	err := s.conn.QueryRowContext(context.Background(), `
		SELECT session_id
		FROM thread_sessions
		WHERE thread_id = ?
		ORDER BY updated_at DESC
		LIMIT 1`, threadID,
	).Scan(&sessionID)
	if err != nil {
		return ""
	}
	return sessionID
}

func (s *localStore) appendEvent(sessionID, kind string, payload map[string]any) (int64, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("Failed to encode the queued event: %w", err)
	}
	result, err := s.conn.ExecContext(context.Background(), `
		INSERT INTO thread_outbox (session_id, kind, payload, created_at)
		VALUES (?, ?, ?, ?)`,
		sessionID, kind, string(data), time.Now().Unix(),
	)
	if err != nil {
		return 0, fmt.Errorf("Failed to queue the thread event: %w", err)
	}
	return result.LastInsertId()
}

func (s *localStore) loadEvents(sessionID string) ([]queuedEvent, error) {
	rows, err := s.conn.QueryContext(context.Background(), `
		SELECT id, kind, payload
		FROM thread_outbox
		WHERE session_id = ?
		ORDER BY id ASC`, sessionID,
	)
	if err != nil {
		return nil, fmt.Errorf("Failed to read queued thread events: %w", err)
	}
	defer rows.Close()

	var events []queuedEvent
	for rows.Next() {
		var (
			event   queuedEvent
			payload string
		)
		if err := rows.Scan(&event.id, &event.kind, &payload); err != nil {
			return nil, fmt.Errorf("Failed to read a queued thread event: %w", err)
		}
		if err := json.Unmarshal([]byte(payload), &event.payload); err != nil {
			continue
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("Failed to read queued thread events: %w", err)
	}
	return events, nil
}

// ack saves the new cursor and removes the events the server accepted in
// one transaction, so an acknowledged event is never sent again.
func (s *localStore) ack(sessionID string, stored index, ids []int64) error {
	ctx := context.Background()
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("Failed to start the thread ack: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO thread_sessions (
			session_id, thread_id, project_key, source, last_sequence, updated_at
		) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			thread_id = excluded.thread_id,
			project_key = excluded.project_key,
			source = excluded.source,
			last_sequence = excluded.last_sequence,
			updated_at = excluded.updated_at`,
		sessionID, stored.ThreadID, stored.ProjectKey, stored.Source, stored.LastSequence, time.Now().Unix(),
	); err != nil {
		return fmt.Errorf("Failed to save the thread cursor: %w", err)
	}
	if len(ids) > 0 {
		placeholders := make([]string, len(ids))
		args := make([]any, 0, len(ids)+1)
		args = append(args, sessionID)
		for i, id := range ids {
			placeholders[i] = "?"
			args = append(args, id)
		}
		query := fmt.Sprintf(
			`DELETE FROM thread_outbox WHERE session_id = ? AND id IN (%s)`,
			strings.Join(placeholders, ","),
		)
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("Failed to confirm sent thread events: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("Failed to confirm sent thread events: %w", err)
	}
	return nil
}

func (s *localStore) pendingSessions() ([]string, error) {
	rows, err := s.conn.QueryContext(context.Background(), `
		SELECT session_id
		FROM thread_outbox
		GROUP BY session_id
		ORDER BY MIN(id) ASC`)
	if err != nil {
		return nil, fmt.Errorf("Failed to read queued thread sessions: %w", err)
	}
	defer rows.Close()

	var sessions []string
	for rows.Next() {
		var sessionID string
		if err := rows.Scan(&sessionID); err != nil {
			return nil, fmt.Errorf("Failed to read a queued thread session: %w", err)
		}
		sessions = append(sessions, sessionID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("Failed to read queued thread sessions: %w", err)
	}
	return sessions, nil
}
