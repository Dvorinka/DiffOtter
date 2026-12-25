-- +goose Up
ALTER TABLE snapshots ADD COLUMN pr_body TEXT
    CHECK (pr_body IS NULL OR char_length(pr_body) <= 65536);
ALTER TABLE runs ADD COLUMN merge_risk JSONB
    CHECK (merge_risk IS NULL OR (jsonb_typeof(merge_risk) = 'object' AND char_length(merge_risk::text) <= 8192));
ALTER TABLE runs ADD COLUMN premerge_checks JSONB NOT NULL DEFAULT '[]'::jsonb
    CHECK (jsonb_typeof(premerge_checks) = 'array' AND char_length(premerge_checks::text) <= 65536);
CREATE TABLE premerge_check_ignores (
    run_id TEXT NOT NULL,
    check_id TEXT NOT NULL,
    actor TEXT NOT NULL,
    actor_id TEXT,
    reason TEXT NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 2000),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (run_id, check_id)
);

-- +goose Down
DROP TABLE premerge_check_ignores;
ALTER TABLE runs DROP COLUMN premerge_checks;
ALTER TABLE runs DROP COLUMN merge_risk;
ALTER TABLE snapshots DROP COLUMN pr_body;
