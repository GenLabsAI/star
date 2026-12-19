-- +goose Up
-- +goose StatementBegin
-- Local record of what the one-time account backfill copied. One row per
-- copied session, message, turn run and memory note, so a second run
-- skips what is already there and never makes a duplicate account copy.
CREATE TABLE IF NOT EXISTS account_backfill (
    kind       TEXT NOT NULL,
    local_id   TEXT NOT NULL,
    account_id TEXT NOT NULL DEFAULT '',
    detail     TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (kind, local_id)
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS account_backfill;
-- +goose StatementEnd
