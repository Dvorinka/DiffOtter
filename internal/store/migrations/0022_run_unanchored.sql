-- +goose Up
ALTER TABLE runs ADD COLUMN unanchored_results JSONB NOT NULL DEFAULT '[]'::jsonb
    CHECK (jsonb_typeof(unanchored_results) = 'array' AND char_length(unanchored_results::text) <= 65536);

-- +goose Down
ALTER TABLE runs DROP COLUMN unanchored_results;
