-- +goose Up
ALTER TABLE deliveries ADD COLUMN next_attempt_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE deliveries DROP COLUMN next_attempt_at;
