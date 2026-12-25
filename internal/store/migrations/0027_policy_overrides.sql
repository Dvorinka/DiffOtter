-- +goose Up
CREATE TABLE policy_overrides (
    workspace_id TEXT NOT NULL,
    repository_id TEXT,
    policy JSONB NOT NULL,
    updated_by TEXT NOT NULL,
    actor_id TEXT,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (jsonb_typeof(policy) = 'object'),
    CHECK (octet_length(policy::text) <= 65536),
    CHECK (char_length(updated_by) <= 200)
);

CREATE UNIQUE INDEX policy_overrides_workspace_scope_idx
    ON policy_overrides (workspace_id)
    WHERE repository_id IS NULL;

CREATE UNIQUE INDEX policy_overrides_repository_scope_idx
    ON policy_overrides (workspace_id, repository_id)
    WHERE repository_id IS NOT NULL;

-- +goose Down
DROP TABLE IF EXISTS policy_overrides;
