-- +goose Up
-- +goose StatementBegin
-- The local record of an account thread: which thread a session points
-- at, its newest sequence, and the events not sent yet. Before this the
-- cursor was a file beside the data directory and the queue lived only
-- in memory, so a restart lost queued events.
CREATE TABLE IF NOT EXISTS thread_sessions (
    session_id    TEXT PRIMARY KEY,
    thread_id     TEXT NOT NULL,
    project_key   TEXT NOT NULL DEFAULT '',
    source        TEXT NOT NULL DEFAULT 'local',
    last_sequence INTEGER NOT NULL DEFAULT 0,
    updated_at    INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS thread_outbox (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL,
    kind       TEXT NOT NULL,
    payload    TEXT NOT NULL,
    created_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_thread_outbox_session ON thread_outbox(session_id, id);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_thread_outbox_session;
DROP TABLE IF EXISTS thread_outbox;
DROP TABLE IF EXISTS thread_sessions;
-- +goose StatementEnd
