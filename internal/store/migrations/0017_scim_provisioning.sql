-- +goose Up
ALTER TABLE principals ADD COLUMN external_id TEXT;
ALTER TABLE principals ADD COLUMN display_name TEXT;
ALTER TABLE principals ADD COLUMN updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW();
CREATE UNIQUE INDEX principals_external_id_unique
    ON principals (external_id)
    WHERE external_id IS NOT NULL;

CREATE TABLE scim_groups (
    id            TEXT PRIMARY KEY,
    display_name  TEXT NOT NULL UNIQUE,
    external_id   TEXT,
    workspace_id  TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    repository_id TEXT REFERENCES repositories(id) ON DELETE CASCADE,
    capability    TEXT NOT NULL CHECK (capability IN ('read', 'review', 'operate')),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX scim_groups_external_id_unique
    ON scim_groups (external_id)
    WHERE external_id IS NOT NULL;

CREATE TABLE scim_group_members (
    group_id     TEXT NOT NULL REFERENCES scim_groups(id) ON DELETE CASCADE,
    principal_id TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (group_id, principal_id)
);

CREATE INDEX scim_group_members_principal_idx
    ON scim_group_members (principal_id, group_id);

-- +goose Down
DROP TABLE IF EXISTS scim_group_members;
DROP TABLE IF EXISTS scim_groups;
DROP INDEX IF EXISTS principals_external_id_unique;
ALTER TABLE principals DROP COLUMN IF EXISTS updated_at;
ALTER TABLE principals DROP COLUMN IF EXISTS display_name;
ALTER TABLE principals DROP COLUMN IF EXISTS external_id;
