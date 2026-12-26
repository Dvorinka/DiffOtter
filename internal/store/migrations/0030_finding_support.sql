-- +goose Up
ALTER TABLE findings ADD COLUMN support JSONB CHECK (support IS NULL OR (jsonb_typeof(support) = 'object' AND char_length(support::text) <= 8192));
ALTER TABLE runs ADD COLUMN support_summary JSONB CHECK (support_summary IS NULL OR (jsonb_typeof(support_summary) = 'object' AND char_length(support_summary::text) <= 8192));

-- +goose Down
ALTER TABLE runs DROP COLUMN support_summary;
ALTER TABLE findings DROP COLUMN support;
