-- +goose Up
CREATE TABLE audit_events (
    id             TEXT PRIMARY KEY,
    occurred_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    workspace_id   TEXT CHECK (workspace_id IS NULL OR char_length(workspace_id) <= 128),
    principal_id   TEXT CHECK (principal_id IS NULL OR char_length(principal_id) <= 128),
    principal_name TEXT CHECK (principal_name IS NULL OR char_length(principal_name) <= 256),
    action         TEXT NOT NULL CHECK (char_length(action) BETWEEN 1 AND 64),
    target_type    TEXT NOT NULL CHECK (char_length(target_type) BETWEEN 1 AND 64),
    target_id      TEXT CHECK (target_id IS NULL OR char_length(target_id) <= 256),
    outcome        TEXT NOT NULL CHECK (outcome IN ('allow', 'deny', 'success', 'failure')),
    detail         JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(detail) = 'object' AND char_length(detail::text) <= 4096),
    request_id     TEXT CHECK (request_id IS NULL OR char_length(request_id) <= 128)
);

CREATE INDEX audit_events_occurred_at_idx
    ON audit_events (occurred_at DESC, id DESC);
CREATE INDEX audit_events_workspace_occurred_idx
    ON audit_events (workspace_id, occurred_at DESC, id DESC)
    WHERE workspace_id IS NOT NULL;
CREATE INDEX audit_events_action_occurred_idx
    ON audit_events (action, occurred_at DESC, id DESC);
CREATE INDEX audit_events_principal_occurred_idx
    ON audit_events (principal_id, occurred_at DESC, id DESC)
    WHERE principal_id IS NOT NULL;
CREATE INDEX audit_events_target_idx
    ON audit_events (target_type, target_id, occurred_at DESC, id DESC);

-- +goose Down
DROP TABLE IF EXISTS audit_events;
