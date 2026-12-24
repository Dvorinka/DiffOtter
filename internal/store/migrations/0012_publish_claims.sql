-- +goose Up
ALTER TABLE publish_intents
    ADD COLUMN idempotency_key TEXT,
    ADD COLUMN attempts INT NOT NULL DEFAULT 0,
    ADD COLUMN claim_expires_at TIMESTAMPTZ,
    ADD COLUMN last_error TEXT NOT NULL DEFAULT '';

ALTER TABLE publish_intents DROP CONSTRAINT publish_intents_state_check;

ALTER TABLE publish_intents
    ADD CONSTRAINT publish_intents_state_check
        CHECK (state IN ('previewed', 'pending', 'published', 'failed', 'superseded', 'unknown'));

CREATE UNIQUE INDEX publish_intents_idempotency_key_idx
    ON publish_intents (idempotency_key)
    WHERE idempotency_key IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS publish_intents_idempotency_key_idx;
ALTER TABLE publish_intents DROP CONSTRAINT publish_intents_state_check;
UPDATE publish_intents SET state='failed' WHERE state='unknown';
ALTER TABLE publish_intents
    ADD CONSTRAINT publish_intents_state_check
        CHECK (state IN ('previewed', 'pending', 'published', 'failed', 'superseded'));
ALTER TABLE publish_intents
    DROP COLUMN last_error,
    DROP COLUMN claim_expires_at,
    DROP COLUMN attempts,
    DROP COLUMN idempotency_key;
