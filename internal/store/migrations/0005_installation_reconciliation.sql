-- +goose Up
CREATE TABLE installations (
    id                      BIGINT PRIMARY KEY,
    account_login           TEXT NOT NULL,
    account_type            TEXT NOT NULL DEFAULT '',
    repository_selection    TEXT NOT NULL DEFAULT 'selected' CHECK (repository_selection IN ('all', 'selected')),
    permissions             JSONB NOT NULL DEFAULT '{}'::jsonb,
    access_state            TEXT NOT NULL DEFAULT 'unknown' CHECK (access_state IN ('active', 'suspended', 'deleted', 'unknown')),
    last_event_at           TIMESTAMPTZ,
    last_event_action       TEXT NOT NULL DEFAULT '',
    last_event_delivery_id  TEXT NOT NULL DEFAULT '',
    last_success_at         TIMESTAMPTZ,
    last_error              TEXT NOT NULL DEFAULT '',
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE repositories
    ADD COLUMN access_state TEXT NOT NULL DEFAULT 'unknown'
        CHECK (access_state IN ('active', 'inactive', 'unknown')),
    ADD COLUMN last_event_at TIMESTAMPTZ,
    ADD COLUMN last_event_action TEXT NOT NULL DEFAULT '',
    ADD COLUMN last_event_delivery_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN last_success_at TIMESTAMPTZ,
    ADD COLUMN last_error TEXT NOT NULL DEFAULT '';

CREATE INDEX repositories_installation_id_idx ON repositories (installation_id);

-- +goose Down
DROP TABLE IF EXISTS installations;
ALTER TABLE repositories DROP COLUMN last_error;
ALTER TABLE repositories DROP COLUMN last_success_at;
ALTER TABLE repositories DROP COLUMN last_event_delivery_id;
ALTER TABLE repositories DROP COLUMN last_event_action;
ALTER TABLE repositories DROP COLUMN last_event_at;
ALTER TABLE repositories DROP COLUMN access_state;
DROP INDEX IF EXISTS repositories_installation_id_idx;