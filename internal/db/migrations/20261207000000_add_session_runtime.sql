-- +goose Up
-- +goose StatementBegin
-- Where a session runs, per session. Deliberately a separate table rather
-- than a column on sessions: it is written when a session is handed off and
-- must not bump sessions.updated_at, which orders the session list. The move
-- is one way, so there is no column for a return.
CREATE TABLE IF NOT EXISTS session_runtime (
    session_id       TEXT PRIMARY KEY,
    where_           TEXT NOT NULL DEFAULT 'local',
    cloud_session_id TEXT NOT NULL DEFAULT '',
    handoff_id       TEXT NOT NULL DEFAULT '',
    state            TEXT NOT NULL DEFAULT 'idle',
    updated_at       INTEGER NOT NULL DEFAULT 0
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS session_runtime;
-- +goose StatementEnd
