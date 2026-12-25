-- +goose Up
ALTER TABLE runs ADD COLUMN finishing_touches JSONB NOT NULL DEFAULT '[]'::jsonb
    CHECK (jsonb_typeof(finishing_touches) = 'array' AND char_length(finishing_touches::text) <= 65536);

-- +goose Down
ALTER TABLE runs DROP COLUMN finishing_touches;
