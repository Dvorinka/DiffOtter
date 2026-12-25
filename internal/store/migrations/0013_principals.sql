-- +goose Up
CREATE TABLE principals (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    token_hash TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    revoked_at TIMESTAMPTZ
);

CREATE TABLE memberships (
    id            TEXT PRIMARY KEY,
    principal_id  TEXT NOT NULL REFERENCES principals(id) ON DELETE CASCADE,
    workspace_id  TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    repository_id TEXT REFERENCES repositories(id) ON DELETE CASCADE,
    capability    TEXT NOT NULL CHECK (capability IN ('read', 'review', 'operate')),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX memberships_principal_idx ON memberships (principal_id, workspace_id, created_at);
CREATE UNIQUE INDEX memberships_workspace_unique
    ON memberships (principal_id, workspace_id, capability)
    WHERE repository_id IS NULL;
CREATE UNIQUE INDEX memberships_repo_unique
    ON memberships (principal_id, workspace_id, repository_id, capability)
    WHERE repository_id IS NOT NULL;

-- +goose Down
DROP TABLE IF EXISTS memberships;
DROP TABLE IF EXISTS principals;
