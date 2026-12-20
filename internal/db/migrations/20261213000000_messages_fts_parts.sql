-- +goose Up
-- The index stores one row per part of a message instead of one row per
-- message, so a hit can say which part of the session matched ("your
-- message", "command", "tool output") and ranking can weigh the user's own
-- words above text deep inside tool output. The table is rebuilt empty; the
-- app reindexes every message on its next start because the index is empty
-- while messages exist.
-- +goose StatementBegin
DROP TABLE IF EXISTS messages_fts;
CREATE VIRTUAL TABLE messages_fts USING fts5(
    content,
    session_id UNINDEXED,
    message_id UNINDEXED,
    role UNINDEXED,
    part UNINDEXED,
    content_rowid=rowid,
    tokenize = 'porter unicode61'
);
-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS messages_fts;
-- +goose StatementBegin
CREATE VIRTUAL TABLE messages_fts USING fts5(
    content,
    session_id UNINDEXED,
    message_id UNINDEXED,
    role UNINDEXED,
    content_rowid=rowid,
    tokenize = 'porter unicode61'
);
-- +goose StatementEnd
