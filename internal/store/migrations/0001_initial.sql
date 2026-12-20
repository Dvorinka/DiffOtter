-- +goose Up
CREATE TABLE workspaces (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE repositories (
    id                     TEXT PRIMARY KEY,
    workspace_id           TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    installation_id        BIGINT NOT NULL,
    provider_repository_id TEXT NOT NULL,
    owner                  TEXT NOT NULL,
    name                   TEXT NOT NULL,
    full_name              TEXT NOT NULL,
    repository_selection   TEXT NOT NULL CHECK (repository_selection IN ('all', 'selected')),
    created_at             TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (installation_id, provider_repository_id)
);

CREATE TABLE deliveries (
    id          TEXT PRIMARY KEY,
    event       TEXT NOT NULL,
    delivery_id TEXT NOT NULL UNIQUE,
    body        BYTEA NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE snapshots (
    id                  TEXT PRIMARY KEY,
    repository_id       TEXT NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    mode                TEXT NOT NULL CHECK (mode IN ('working_tree', 'staged', 'base')),
    base                TEXT NOT NULL,
    head                TEXT NOT NULL,
    patch_digest        TEXT NOT NULL,
    complete            BOOLEAN NOT NULL DEFAULT TRUE,
    incomplete_reasons  JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE runs (
    id             TEXT PRIMARY KEY,
    snapshot_id    TEXT NOT NULL REFERENCES snapshots(id) ON DELETE CASCADE,
    policy_revision TEXT NOT NULL,
    state          TEXT NOT NULL CHECK (state IN ('completed', 'incomplete', 'failed', 'superseded')),
    verdict        TEXT NOT NULL CHECK (verdict IN ('unknown', 'clean', 'needs_attention')),
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at   TIMESTAMPTZ
);

CREATE TABLE findings (
    id        TEXT PRIMARY KEY,
    run_id    TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    severity  TEXT NOT NULL CHECK (severity IN ('info', 'warning', 'error')),
    category  TEXT NOT NULL,
    message   TEXT NOT NULL,
    evidence  JSONB NOT NULL DEFAULT '[]'::jsonb,
    suppressed BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- +goose Down
DROP TABLE IF EXISTS findings;
DROP TABLE IF EXISTS runs;
DROP TABLE IF EXISTS snapshots;
DROP TABLE IF EXISTS deliveries;
DROP TABLE IF EXISTS repositories;
DROP TABLE IF EXISTS workspaces;
