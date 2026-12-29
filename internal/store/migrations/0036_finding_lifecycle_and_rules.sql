-- +goose Up
ALTER TABLE findings ADD COLUMN IF NOT EXISTS lifecycle_state TEXT NOT NULL DEFAULT 'posted';
ALTER TABLE findings ADD COLUMN IF NOT EXISTS fingerprint TEXT NOT NULL DEFAULT '';
ALTER TABLE findings ADD COLUMN IF NOT EXISTS resolved_in_snapshot_id TEXT;

CREATE INDEX IF NOT EXISTS findings_fingerprint_idx ON findings (fingerprint) WHERE fingerprint <> '';

CREATE TABLE IF NOT EXISTS custom_rules (
    id              TEXT PRIMARY KEY,
    workspace_id    TEXT NOT NULL,
    repository_id   TEXT,
    rule_key        TEXT NOT NULL DEFAULT '',
    title           TEXT NOT NULL,
    category        TEXT NOT NULL DEFAULT 'correctness',
    severity        TEXT NOT NULL DEFAULT 'warning' CHECK (severity IN ('info', 'warning', 'error')),
    path_pattern    TEXT NOT NULL DEFAULT '',
    instruction     TEXT NOT NULL,
    mode            TEXT NOT NULL DEFAULT 'active' CHECK (mode IN ('active', 'shadow_only', 'paused')),
    source          TEXT NOT NULL DEFAULT 'custom', -- custom | library | imported_agents | imported_claude | imported_cursor
    paused_reason   TEXT NOT NULL DEFAULT '',
    enabled         BOOLEAN NOT NULL DEFAULT TRUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS custom_rules_workspace_idx ON custom_rules (workspace_id, mode, enabled);

CREATE TABLE IF NOT EXISTS rule_stats (
    workspace_id      TEXT NOT NULL,
    rule_key          TEXT NOT NULL,
    total_findings    INTEGER NOT NULL DEFAULT 0,
    fixed_count       INTEGER NOT NULL DEFAULT 0,
    dismissed_count   INTEGER NOT NULL DEFAULT 0,
    merged_open_count INTEGER NOT NULL DEFAULT 0,
    suggested_pause   BOOLEAN NOT NULL DEFAULT FALSE,
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (workspace_id, rule_key)
);

CREATE TABLE IF NOT EXISTS runtime_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL DEFAULT '',
    secret     BOOLEAN NOT NULL DEFAULT FALSE,
    updated_by TEXT NOT NULL DEFAULT 'operator',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE repositories ADD COLUMN IF NOT EXISTS notice_dismissed_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE repositories DROP COLUMN IF EXISTS notice_dismissed_at;
DROP TABLE IF EXISTS runtime_settings;
DROP TABLE IF EXISTS rule_stats;
DROP TABLE IF EXISTS custom_rules;
DROP INDEX IF EXISTS findings_fingerprint_idx;
ALTER TABLE findings DROP COLUMN IF EXISTS resolved_in_snapshot_id;
ALTER TABLE findings DROP COLUMN IF EXISTS fingerprint;
ALTER TABLE findings DROP COLUMN IF EXISTS lifecycle_state;
