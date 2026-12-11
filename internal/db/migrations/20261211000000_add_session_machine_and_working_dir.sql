-- +goose Up
-- +goose StatementBegin
ALTER TABLE sessions ADD COLUMN machine TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN working_dir TEXT NOT NULL DEFAULT '';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE sessions DROP COLUMN working_dir;
ALTER TABLE sessions DROP COLUMN machine;
-- +goose StatementEnd
