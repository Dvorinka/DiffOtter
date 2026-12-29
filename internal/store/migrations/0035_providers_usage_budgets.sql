-- +goose Up
CREATE TABLE IF NOT EXISTS providers (
    id              TEXT PRIMARY KEY,
    workspace_id    TEXT NOT NULL,
    name            TEXT NOT NULL,
    protocol        TEXT NOT NULL CHECK (protocol IN ('openai_chat', 'openai_responses', 'anthropic', 'gemini', 'ollama', 'local_command')),
    base_url        TEXT NOT NULL DEFAULT '',
    sealed_key      TEXT NOT NULL DEFAULT '',
    key_hint        TEXT NOT NULL DEFAULT '',
    enabled         BOOLEAN NOT NULL DEFAULT TRUE,
    position        INTEGER NOT NULL DEFAULT 0,
    free_only       BOOLEAN NOT NULL DEFAULT FALSE,
    timeout_seconds INTEGER NOT NULL DEFAULT 90,
    max_retries     INTEGER NOT NULL DEFAULT 2,
    cooldown_until  TIMESTAMPTZ,
    last_check_at   TIMESTAMPTZ,
    last_check_ms   INTEGER,
    last_error      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS providers_workspace_pos_idx ON providers (workspace_id, position, id);

CREATE TABLE IF NOT EXISTS provider_models (
    provider_id                TEXT NOT NULL REFERENCES providers(id) ON DELETE CASCADE,
    model_id                   TEXT NOT NULL,
    display_name               TEXT NOT NULL DEFAULT '',
    context_window             INTEGER NOT NULL DEFAULT 0,
    input_price_per_1m         DOUBLE PRECISION,
    cached_input_price_per_1m  DOUBLE PRECISION,
    output_price_per_1m        DOUBLE PRECISION,
    price_source               TEXT NOT NULL DEFAULT '',
    price_updated_at           TIMESTAMPTZ,
    PRIMARY KEY (provider_id, model_id)
);

CREATE TABLE IF NOT EXISTS provider_routing (
    id                  TEXT PRIMARY KEY,
    workspace_id        TEXT NOT NULL,
    repository_id       TEXT,
    step                TEXT NOT NULL CHECK (step IN ('default', 'first_read', 'second_look', 'summary', 'comment_reply')),
    provider_ids        JSONB NOT NULL DEFAULT '[]'::jsonb,
    failover_conditions JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS provider_routing_scope_step_idx
    ON provider_routing (workspace_id, COALESCE(repository_id, ''), step);

CREATE TABLE IF NOT EXISTS provider_calls (
    id                  TEXT PRIMARY KEY,
    workspace_id        TEXT NOT NULL,
    repository_id       TEXT NOT NULL DEFAULT '',
    snapshot_id         TEXT NOT NULL DEFAULT '',
    run_id              TEXT NOT NULL DEFAULT '',
    step                TEXT NOT NULL DEFAULT 'first_read',
    attempt             INTEGER NOT NULL DEFAULT 1,
    provider_id         TEXT NOT NULL DEFAULT '',
    provider_name       TEXT NOT NULL DEFAULT '',
    protocol            TEXT NOT NULL DEFAULT '',
    model               TEXT NOT NULL DEFAULT '',
    input_tokens        BIGINT NOT NULL DEFAULT 0,
    cached_input_tokens BIGINT NOT NULL DEFAULT 0,
    cache_write_tokens  BIGINT NOT NULL DEFAULT 0,
    output_tokens       BIGINT NOT NULL DEFAULT 0,
    reasoning_tokens    BIGINT NOT NULL DEFAULT 0,
    duration_ms         BIGINT NOT NULL DEFAULT 0,
    outcome             TEXT NOT NULL DEFAULT 'ok',
    error_code          TEXT NOT NULL DEFAULT '',
    cost_usd            DOUBLE PRECISION,
    cost_known          BOOLEAN NOT NULL DEFAULT FALSE,
    cost_source         TEXT NOT NULL DEFAULT 'unknown',
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS provider_calls_workspace_created_idx ON provider_calls (workspace_id, created_at DESC);
CREATE INDEX IF NOT EXISTS provider_calls_run_attempt_idx ON provider_calls (run_id, attempt);

CREATE TABLE IF NOT EXISTS budgets (
    id                TEXT PRIMARY KEY,
    workspace_id      TEXT NOT NULL,
    repository_id     TEXT,
    monthly_limit_usd DOUBLE PRECISION,
    per_pr_limit_usd  DOUBLE PRECISION,
    warn_percent      INTEGER NOT NULL DEFAULT 80,
    exceeded_action   TEXT NOT NULL DEFAULT 'free_or_local' CHECK (exceeded_action IN ('free_or_local', 'deterministic_only', 'alert_only')),
    enabled           BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS budgets_scope_idx
    ON budgets (workspace_id, COALESCE(repository_id, ''));

CREATE TABLE IF NOT EXISTS budget_reservations (
    id           TEXT PRIMARY KEY,
    budget_id    TEXT NOT NULL REFERENCES budgets(id) ON DELETE CASCADE,
    run_id       TEXT NOT NULL,
    reserved_usd DOUBLE PRECISION NOT NULL DEFAULT 0,
    settled_usd  DOUBLE PRECISION,
    state        TEXT NOT NULL CHECK (state IN ('reserved', 'settled', 'released', 'expired')),
    expires_at   TIMESTAMPTZ NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS budget_reservations_budget_created_idx ON budget_reservations (budget_id, created_at DESC);
CREATE INDEX IF NOT EXISTS runs_created_at_idx ON runs (created_at DESC);

-- +goose Down
DROP INDEX IF EXISTS runs_created_at_idx;
DROP TABLE IF EXISTS budget_reservations;
DROP TABLE IF EXISTS budgets;
DROP TABLE IF EXISTS provider_calls;
DROP TABLE IF EXISTS provider_routing;
DROP TABLE IF EXISTS provider_models;
DROP TABLE IF EXISTS providers;
