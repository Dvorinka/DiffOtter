-- +goose Up
ALTER TABLE runs ADD COLUMN policy_source TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN usage JSONB;

-- +goose Down
ALTER TABLE runs DROP COLUMN usage;
ALTER TABLE runs DROP COLUMN policy_source;