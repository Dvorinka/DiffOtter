-- +goose Up
ALTER TABLE publish_intents DROP CONSTRAINT IF EXISTS publish_intents_mode_check;

ALTER TABLE publish_intents
    ADD CONSTRAINT publish_intents_mode_check
        CHECK (mode IN ('preview', 'advisory_check', 'review_comment', 'fix_pr'));

-- +goose Down
DELETE FROM publish_intents WHERE mode = 'fix_pr';
ALTER TABLE publish_intents DROP CONSTRAINT IF EXISTS publish_intents_mode_check;
ALTER TABLE publish_intents
    ADD CONSTRAINT publish_intents_mode_check
        CHECK (mode IN ('preview', 'advisory_check', 'review_comment'));
