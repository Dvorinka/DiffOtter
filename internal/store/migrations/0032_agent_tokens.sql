-- +goose Up
ALTER TABLE principals
    ADD COLUMN IF NOT EXISTS description TEXT NOT NULL DEFAULT '';

ALTER TABLE principals
    ADD COLUMN IF NOT EXISTS last_client TEXT NOT NULL DEFAULT '';

ALTER TABLE principals
    ADD COLUMN IF NOT EXISTS last_connected_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE principals DROP COLUMN IF EXISTS last_connected_at;
ALTER TABLE principals DROP COLUMN IF EXISTS last_client;
ALTER TABLE principals DROP COLUMN IF EXISTS description;
