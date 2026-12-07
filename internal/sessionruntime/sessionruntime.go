// Package sessionruntime keeps the durable answer to "where does this
// session run".
//
// A session's turns either execute on the machine the user is sitting at
// or on a cloud machine, and that answer has to outlive the process: it
// is written when a cloud turn starts and when /cloud changes the mode,
// then read back when the session is reopened. Before this record
// existed the answer lived only in a map on the TUI model, so restarting
// Star silently turned a cloud session into a local one.
//
// The record is a table of its own rather than a column on sessions: it
// is written on every cloud turn start and must not bump
// sessions.updated_at, which orders the session list. See
// docs/design/local-cloud-handoff.md §4.2.
package sessionruntime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// Where names the machine a session's turns run on.
type Where string

const (
	// WhereLocal means turns run on the machine running Star.
	WhereLocal Where = "local"
	// WhereCloud means turns run on a cloud machine through the relay.
	WhereCloud Where = "cloud"
)

// StateIdle is the resting state: the session is not mid-handoff.
const StateIdle = "idle"

// StateMoving is written when a tree has been published and the next
// cloud turn will pick it up. The remaining design states (exporting,
// rebuilding, interrupted) are still reserved.
const StateMoving = "moving"

// ErrNotFound means the session has no record yet. That is the honest
// state of a session whose first turn has not run in this version: it
// has never run in the cloud, so readers treat it as local.
var ErrNotFound = errors.New("Session runtime not recorded")

// Runtime is the persisted location record for one session.
type Runtime struct {
	SessionID string
	// Where is the machine the session's turns run on.
	Where Where
	// CloudSessionID is the cloud ACP session the session is attached
	// to, empty until a cloud turn has started.
	CloudSessionID string
	// HandoffID names the tree bundle a handoff moved, when one did.
	// Slice 1 never writes it.
	HandoffID string
	// State is the handoff state machine position (StateIdle today).
	State string
	// Origin names the machine that last recorded this row, so a later
	// slice can say "moved here from laptop".
	Origin string
	// UpdatedAt is the unix time of the last write.
	UpdatedAt int64
}

// Store reads and writes the session_runtime table.
type Store struct {
	conn *sql.DB
}

// NewStore returns a store over the given connection.
func NewStore(conn *sql.DB) *Store {
	return &Store{conn: conn}
}

// Get reads the session's record. A session that has never run in the
// cloud has no row and yields ErrNotFound.
func (s *Store) Get(ctx context.Context, sessionID string) (Runtime, error) {
	if s == nil || s.conn == nil || sessionID == "" {
		return Runtime{}, ErrNotFound
	}
	var rt Runtime
	err := s.conn.QueryRowContext(ctx, `
		SELECT session_id, where_, cloud_session_id, handoff_id, state, origin, updated_at
		FROM session_runtime
		WHERE session_id = ?`, sessionID,
	).Scan(
		&rt.SessionID, &rt.Where, &rt.CloudSessionID, &rt.HandoffID,
		&rt.State, &rt.Origin, &rt.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Runtime{}, ErrNotFound
	}
	if err != nil {
		return Runtime{}, fmt.Errorf("Failed to read session runtime: %w", err)
	}
	return rt, nil
}

// SetWhere records where the session's turns now run. Switching to local
// forgets the cloud session id, since nothing is attached any more;
// switching to cloud keeps the one already known until the next turn
// announces its own.
func (s *Store) SetWhere(ctx context.Context, sessionID string, where Where) error {
	if sessionID == "" {
		return nil
	}
	if where != WhereLocal && where != WhereCloud {
		return fmt.Errorf("Unknown session location %q", where)
	}
	if s == nil || s.conn == nil {
		return nil
	}
	_, err := s.conn.ExecContext(ctx, `
		INSERT INTO session_runtime (session_id, where_, cloud_session_id, state, origin, updated_at)
		VALUES (?, ?, '', ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			where_ = excluded.where_,
			cloud_session_id = CASE
				WHEN excluded.where_ = 'cloud' THEN session_runtime.cloud_session_id
				ELSE ''
			END,
			origin = excluded.origin,
			updated_at = excluded.updated_at`,
		sessionID, string(where), StateIdle, MachineLabel(), time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("Failed to record session location: %w", err)
	}
	return nil
}

// SetHandoff records that the session's working tree was published as a
// handoff and is waiting to be applied on a cloud machine. It also moves
// the session's location to the cloud, because the next turn runs there.
func (s *Store) SetHandoff(ctx context.Context, sessionID, handoffID, state string) error {
	if sessionID == "" {
		return nil
	}
	if state == "" {
		state = StateIdle
	}
	if s == nil || s.conn == nil {
		return nil
	}
	_, err := s.conn.ExecContext(ctx, `
		INSERT INTO session_runtime (session_id, where_, cloud_session_id, handoff_id, state, origin, updated_at)
		VALUES (?, ?, '', ?, ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			where_ = excluded.where_,
			handoff_id = excluded.handoff_id,
			state = excluded.state,
			origin = excluded.origin,
			updated_at = excluded.updated_at`,
		sessionID, string(WhereCloud), handoffID, state, MachineLabel(), time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("Failed to record handoff: %w", err)
	}
	return nil
}

// SetLocalHandoff records that the session's working tree came back to
// this machine. It keeps the handoff id the return bundle was built from,
// so a reader can say which crossing the tree came home on, and it drops
// the cloud session id because nothing is attached any more.
func (s *Store) SetLocalHandoff(ctx context.Context, sessionID, handoffID string) error {
	if sessionID == "" {
		return nil
	}
	if s == nil || s.conn == nil {
		return nil
	}
	_, err := s.conn.ExecContext(ctx, `
		INSERT INTO session_runtime (session_id, where_, cloud_session_id, handoff_id, state, origin, updated_at)
		VALUES (?, ?, '', ?, ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			where_ = excluded.where_,
			cloud_session_id = '',
			handoff_id = excluded.handoff_id,
			state = excluded.state,
			origin = excluded.origin,
			updated_at = excluded.updated_at`,
		sessionID, string(WhereLocal), handoffID, StateIdle, MachineLabel(), time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("Failed to record the returned handoff: %w", err)
	}
	return nil
}

// SetCloudSession records that a cloud turn is running for the session,
// and which cloud session it is attached to. An empty cloudSessionID is
// valid: the turn has started but the runner has not named itself yet.
func (s *Store) SetCloudSession(ctx context.Context, sessionID, cloudSessionID string) error {
	if sessionID == "" {
		return nil
	}
	if s == nil || s.conn == nil {
		return nil
	}
	_, err := s.conn.ExecContext(ctx, `
		INSERT INTO session_runtime (session_id, where_, cloud_session_id, state, origin, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			where_ = excluded.where_,
			cloud_session_id = excluded.cloud_session_id,
			origin = excluded.origin,
			updated_at = excluded.updated_at`,
		sessionID, string(WhereCloud), cloudSessionID, StateIdle, MachineLabel(), time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("Failed to record cloud session: %w", err)
	}
	return nil
}

// Delete forgets the session's record. It runs when the session itself is
// deleted so a long-lived data directory does not accumulate rows for
// sessions the user removed.
func (s *Store) Delete(ctx context.Context, sessionID string) error {
	if s == nil || s.conn == nil || sessionID == "" {
		return nil
	}
	if _, err := s.conn.ExecContext(ctx, `DELETE FROM session_runtime WHERE session_id = ?`, sessionID); err != nil {
		return fmt.Errorf("Failed to delete session runtime: %w", err)
	}
	return nil
}

// MachineLabel names this machine in a runtime record. It is the host
// name, so a user with a laptop and a desktop can tell the records apart;
// an empty host name falls back to a stable phrase rather than "".
func MachineLabel() string {
	host, err := os.Hostname()
	if err != nil {
		return "this machine"
	}
	if host = strings.TrimSpace(host); host == "" {
		return "this machine"
	}
	return host
}
