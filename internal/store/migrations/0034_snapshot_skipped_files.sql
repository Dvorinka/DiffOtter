-- +goose Up
-- Explicit skipped files (binary, generated, too large) are stored separately
-- from blocking incomplete gaps so a review can finish with partial coverage.
ALTER TABLE snapshots ADD COLUMN IF NOT EXISTS skipped_files JSONB NOT NULL DEFAULT '[]'::jsonb;

-- +goose Down
ALTER TABLE snapshots DROP COLUMN IF EXISTS skipped_files;
