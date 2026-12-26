-- +goose Up
ALTER TABLE principals
    ADD COLUMN description TEXT NOT NULL DEFAULT '';

ALTER TABLE principals
    ADD COLUMN last_client TEXT NOT NULL DEFAULT '';

ALTER TABLE principals
    ADD COLUMN last_connected_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE principals DROP COLUMN last_connected_at;
ALTER TABLE principals DROP COLUMN last_client;
ALTER TABLE principals DROP COLUMN description;
