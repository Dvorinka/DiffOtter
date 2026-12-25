-- +goose Up
CREATE TABLE webhook_outbox (
    id TEXT PRIMARY KEY,
    destination_id TEXT NOT NULL,
    destination_url TEXT NOT NULL,
    event_type TEXT NOT NULL,
    payload JSONB NOT NULL,
    payload_sha256 TEXT NOT NULL,
    dedupe_key TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'delivered', 'dead')),
    attempts INT NOT NULL DEFAULT 0,
    claimed_at TIMESTAMPTZ,
    next_attempt_at TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '' CHECK (char_length(last_error) <= 2000),
    created_at TIMESTAMPTZ NOT NULL,
    delivered_at TIMESTAMPTZ,
    CHECK (char_length(payload::text) <= 262144)
);

CREATE UNIQUE INDEX webhook_outbox_dedupe_key_idx
    ON webhook_outbox (dedupe_key);

CREATE INDEX webhook_outbox_state_next_idx
    ON webhook_outbox (state, next_attempt_at);

-- +goose Down
DROP TABLE IF EXISTS webhook_outbox;
