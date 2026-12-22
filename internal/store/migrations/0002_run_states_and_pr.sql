-- +goose Up
ALTER TABLE runs DROP CONSTRAINT runs_state_check;
ALTER TABLE runs ADD CONSTRAINT runs_state_check CHECK (state IN ('pending', 'completed', 'incomplete', 'failed', 'superseded', 'canceled'));
ALTER TABLE snapshots ADD COLUMN pull_request_number BIGINT;

-- +goose Down
ALTER TABLE snapshots DROP COLUMN pull_request_number;
ALTER TABLE runs DROP CONSTRAINT runs_state_check;
ALTER TABLE runs ADD CONSTRAINT runs_state_check CHECK (state IN ('completed', 'incomplete', 'failed', 'superseded'));
