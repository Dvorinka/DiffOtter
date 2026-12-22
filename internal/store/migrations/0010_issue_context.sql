-- +goose Up
ALTER TABLE snapshots
    ADD COLUMN IF NOT EXISTS issue_context JSONB NOT NULL DEFAULT '[]'::jsonb;

-- +goose Down
ALTER TABLE snapshots
    DROP COLUMN IF EXISTS issue_context;
