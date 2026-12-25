-- +goose Up
CREATE INDEX CONCURRENTLY IF NOT EXISTS deliveries_pending_due_idx ON deliveries (created_at, id) WHERE work_state = 'pending';
CREATE INDEX CONCURRENTLY IF NOT EXISTS deliveries_claimed_expiry_idx ON deliveries (claimed_at, id) WHERE work_state = 'claimed';
-- R40-01 measured hot-path index: PR-scoped snapshot metadata ordered by created_at previously filtered every repository snapshot.
CREATE INDEX CONCURRENTLY IF NOT EXISTS snapshots_repo_pr_created_idx ON snapshots (repository_id, pull_request_number, created_at, id);

-- +goose Down
DROP INDEX IF EXISTS snapshots_repo_pr_created_idx;
DROP INDEX IF EXISTS deliveries_claimed_expiry_idx;
DROP INDEX IF EXISTS deliveries_pending_due_idx;
