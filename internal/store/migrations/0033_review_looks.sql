-- +goose Up
CREATE TABLE review_looks (
    id TEXT PRIMARY KEY,
    workspace_id TEXT NOT NULL,
    name TEXT NOT NULL,
    appearance JSONB NOT NULL,
    created_by TEXT NOT NULL,
    actor_id TEXT,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (jsonb_typeof(appearance) = 'object'),
    CHECK (octet_length(appearance::text) <= 4096),
    CHECK (char_length(name) BETWEEN 1 AND 60),
    CHECK (char_length(created_by) <= 200)
);

CREATE UNIQUE INDEX review_looks_workspace_name_idx
    ON review_looks (workspace_id, name);

-- +goose Down
DROP TABLE IF EXISTS review_looks;
