-- +goose Up
ALTER TABLE snapshots
    ADD COLUMN pr_title TEXT NOT NULL DEFAULT '',
    ADD COLUMN pr_author TEXT NOT NULL DEFAULT '',
    ADD COLUMN pr_url TEXT NOT NULL DEFAULT '',
    ADD COLUMN base_ref TEXT NOT NULL DEFAULT '',
    ADD COLUMN head_ref TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS snapshots_repo_created_idx ON snapshots (repository_id, created_at DESC);
CREATE INDEX IF NOT EXISTS snapshots_repo_pr_commits_idx ON snapshots (repository_id, pull_request_number, base, head);
CREATE INDEX IF NOT EXISTS runs_snapshot_created_idx ON runs (snapshot_id, created_at DESC);
CREATE INDEX IF NOT EXISTS findings_run_created_idx ON findings (run_id, created_at);
CREATE INDEX IF NOT EXISTS repositories_workspace_idx ON repositories (workspace_id, created_at);
CREATE INDEX IF NOT EXISTS repositories_owner_name_idx ON repositories (owner, name, created_at DESC);
CREATE INDEX IF NOT EXISTS deliveries_work_state_created_idx ON deliveries (work_state, created_at);

-- +goose Down
DROP INDEX IF EXISTS deliveries_work_state_created_idx;
DROP INDEX IF EXISTS repositories_owner_name_idx;
DROP INDEX IF EXISTS repositories_workspace_idx;
DROP INDEX IF EXISTS findings_run_created_idx;
DROP INDEX IF EXISTS runs_snapshot_created_idx;
DROP INDEX IF EXISTS snapshots_repo_pr_commits_idx;
DROP INDEX IF EXISTS snapshots_repo_created_idx;
ALTER TABLE snapshots
    DROP COLUMN head_ref,
    DROP COLUMN base_ref,
    DROP COLUMN pr_url,
    DROP COLUMN pr_author,
    DROP COLUMN pr_title;
