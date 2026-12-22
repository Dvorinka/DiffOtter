-- +goose Up
ALTER TABLE deliveries ADD COLUMN work_state TEXT NOT NULL DEFAULT 'pending'
    CHECK (work_state IN ('pending', 'claimed', 'done', 'dead'));
ALTER TABLE deliveries ADD COLUMN attempts INT NOT NULL DEFAULT 0;
ALTER TABLE deliveries ADD COLUMN claimed_at TIMESTAMPTZ;
ALTER TABLE deliveries ADD COLUMN last_error TEXT NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN coverage JSONB;
ALTER TABLE runs ADD COLUMN incomplete_reasons JSONB;

-- +goose Down
ALTER TABLE runs DROP COLUMN incomplete_reasons;
ALTER TABLE runs DROP COLUMN coverage;
ALTER TABLE deliveries DROP COLUMN last_error;
ALTER TABLE deliveries DROP COLUMN claimed_at;
ALTER TABLE deliveries DROP COLUMN attempts;
ALTER TABLE deliveries DROP COLUMN work_state;
