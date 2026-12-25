-- +goose Up
ALTER TABLE runs ADD COLUMN docstring_suggestions JSONB NOT NULL DEFAULT '[]'::jsonb
    CHECK (jsonb_typeof(docstring_suggestions) = 'array' AND char_length(docstring_suggestions::text) <= 65536);

-- +goose Down
ALTER TABLE runs DROP COLUMN docstring_suggestions;
