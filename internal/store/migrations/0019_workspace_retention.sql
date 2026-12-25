-- +goose Up
ALTER TABLE workspaces ADD COLUMN retention_days INTEGER
    CHECK (retention_days IS NULL OR (retention_days BETWEEN 1 AND 3650));

-- +goose Down
ALTER TABLE workspaces DROP COLUMN retention_days;
