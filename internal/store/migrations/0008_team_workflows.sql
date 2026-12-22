-- +goose Up
ALTER TABLE repositories
    ADD COLUMN publish_enabled BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE publish_intents
    ADD COLUMN external_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN external_url TEXT NOT NULL DEFAULT '',
    ADD COLUMN reconciled BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE learned_rules (
    id                TEXT PRIMARY KEY,
    workspace_id      TEXT NOT NULL,
    repository_id     TEXT,
    category          TEXT NOT NULL,
    path_pattern      TEXT NOT NULL DEFAULT '',
    reason            TEXT NOT NULL,
    status            TEXT NOT NULL CHECK (status IN ('proposed', 'approved', 'revoked')),
    source_finding_id TEXT NOT NULL DEFAULT '',
    proposed_by       TEXT NOT NULL,
    reviewed_by       TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX learned_rules_workspace_id_idx ON learned_rules (workspace_id, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS learned_rules;
ALTER TABLE publish_intents
    DROP COLUMN reconciled,
    DROP COLUMN external_url,
    DROP COLUMN external_id;
ALTER TABLE repositories
    DROP COLUMN publish_enabled;
