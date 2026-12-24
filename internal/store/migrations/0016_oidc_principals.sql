-- +goose Up
ALTER TABLE principals ADD COLUMN oidc_issuer TEXT;
ALTER TABLE principals ADD COLUMN oidc_subject TEXT;
CREATE UNIQUE INDEX principals_oidc_unique
    ON principals (oidc_issuer, oidc_subject)
    WHERE oidc_issuer IS NOT NULL AND oidc_subject IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS principals_oidc_unique;
ALTER TABLE principals DROP COLUMN IF EXISTS oidc_subject;
ALTER TABLE principals DROP COLUMN IF EXISTS oidc_issuer;
