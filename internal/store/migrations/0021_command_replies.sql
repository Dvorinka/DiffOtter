-- +goose Up
CREATE TABLE command_replies (
    id TEXT PRIMARY KEY,
    forge TEXT NOT NULL DEFAULT 'github',
    repository_id TEXT NOT NULL,
    pull_number BIGINT NOT NULL,
    comment_id BIGINT NOT NULL,
    head_sha TEXT NOT NULL,
    command TEXT NOT NULL,
    finding_id TEXT NOT NULL DEFAULT '',
    outcome TEXT NOT NULL,
    state TEXT NOT NULL,
    reply_body TEXT NOT NULL,
    idempotency_key TEXT,
    external_id TEXT NOT NULL DEFAULT '',
    external_url TEXT NOT NULL DEFAULT '',
    reconciled BOOLEAN NOT NULL DEFAULT FALSE,
    attempts INT NOT NULL DEFAULT 0,
    claim_expires_at TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL
);

CREATE UNIQUE INDEX command_replies_idempotency_key_idx
    ON command_replies (idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE INDEX command_replies_repo_pull_idx
    ON command_replies (repository_id, pull_number, created_at);

-- +goose Down
DROP TABLE IF EXISTS command_replies;
