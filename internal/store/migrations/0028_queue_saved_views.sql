-- +goose Up
CREATE TABLE queue_saved_views (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL,
    name TEXT NOT NULL,
    filters JSONB NOT NULL,
    created_by TEXT NOT NULL,
    actor_id TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (jsonb_typeof(filters) = 'object'),
    CHECK (octet_length(filters::text) <= 8192),
    CHECK (char_length(name) BETWEEN 1 AND 80),
    CHECK (char_length(created_by) <= 200)
);

CREATE UNIQUE INDEX queue_saved_views_workspace_name_idx
    ON queue_saved_views (workspace_id, name);

CREATE INDEX queue_saved_views_workspace_created_idx
    ON queue_saved_views (workspace_id, created_at);

-- +goose Down
DROP TABLE IF EXISTS queue_saved_views;
