-- +goose Up
ALTER TABLE finding_audits ADD COLUMN actor_id TEXT;
ALTER TABLE file_reviews ADD COLUMN actor_id TEXT;
ALTER TABLE review_notes ADD COLUMN actor_id TEXT;
ALTER TABLE publish_intents ADD COLUMN actor_id TEXT;
ALTER TABLE learned_rules ADD COLUMN actor_id TEXT;

-- +goose Down
ALTER TABLE learned_rules DROP COLUMN actor_id;
ALTER TABLE publish_intents DROP COLUMN actor_id;
ALTER TABLE review_notes DROP COLUMN actor_id;
ALTER TABLE file_reviews DROP COLUMN actor_id;
ALTER TABLE finding_audits DROP COLUMN actor_id;
