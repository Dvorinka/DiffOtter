-- +goose Up
ALTER TABLE findings ADD COLUMN suggestions JSONB NOT NULL DEFAULT '[]'::jsonb
    CHECK (jsonb_typeof(suggestions) = 'array' AND char_length(suggestions::text) <= 65536);

-- +goose Down
ALTER TABLE findings DROP COLUMN suggestions;
