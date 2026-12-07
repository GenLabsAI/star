-- +goose Up
-- +goose StatementBegin
-- The single-writer lease for a session's working tree. One row per
-- session, held by exactly one machine at a time. See
-- docs/design/local-cloud-handoff.md §5.5.
--
-- The design names session_id, holder, epoch, handoff_id, acquired_at,
-- expires_at and released_at. branch, base, index_tree and worktree_tree
-- are extra: they are the out-of-band handoff record a restarted Star
-- needs to rebuild the CloudRef for the return trip without keeping the
-- bundle in memory. They are still ownership metadata, not payload.
CREATE TABLE IF NOT EXISTS handoff_lease (
    session_id    TEXT PRIMARY KEY,
    holder        TEXT NOT NULL DEFAULT '',
    epoch         INTEGER NOT NULL DEFAULT 0,
    handoff_id    TEXT NOT NULL DEFAULT '',
    branch        TEXT NOT NULL DEFAULT '',
    base          TEXT NOT NULL DEFAULT '',
    index_tree    TEXT NOT NULL DEFAULT '',
    worktree_tree TEXT NOT NULL DEFAULT '',
    acquired_at   INTEGER NOT NULL DEFAULT 0,
    expires_at    INTEGER NOT NULL DEFAULT 0,
    released_at   INTEGER NOT NULL DEFAULT 0
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS handoff_lease;
-- +goose StatementEnd
