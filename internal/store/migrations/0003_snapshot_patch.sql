-- +goose Up
ALTER TABLE snapshots ADD COLUMN patch BYTEA;

-- +goose Down
ALTER TABLE snapshots DROP COLUMN patch;
