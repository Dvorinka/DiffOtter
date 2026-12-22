-- +goose Up
ALTER TABLE findings
    ADD COLUMN suppression_reason TEXT NOT NULL DEFAULT '',
    ADD COLUMN disposition TEXT NOT NULL DEFAULT 'open'
        CHECK (disposition IN ('open', 'accepted', 'dismissed', 'resolved')),
    ADD COLUMN disposition_note TEXT NOT NULL DEFAULT '',
    ADD COLUMN disposition_by TEXT NOT NULL DEFAULT '',
    ADD COLUMN disposition_at TIMESTAMPTZ,
    ADD COLUMN version INT NOT NULL DEFAULT 1;

CREATE TABLE finding_audits (
    id                   TEXT PRIMARY KEY,
    finding_id           TEXT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
    actor                TEXT NOT NULL,
    previous_disposition TEXT NOT NULL,
    new_disposition      TEXT NOT NULL,
    note                 TEXT NOT NULL DEFAULT '',
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX finding_audits_finding_id_idx ON finding_audits (finding_id, created_at);

CREATE TABLE file_reviews (
    id             TEXT PRIMARY KEY,
    snapshot_id    TEXT NOT NULL REFERENCES snapshots(id) ON DELETE CASCADE,
    path           TEXT NOT NULL,
    content_digest TEXT NOT NULL DEFAULT '',
    reviewed       BOOLEAN NOT NULL DEFAULT TRUE,
    reviewer       TEXT NOT NULL DEFAULT '',
    reviewed_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (snapshot_id, path)
);

CREATE TABLE review_notes (
    id          TEXT PRIMARY KEY,
    snapshot_id TEXT NOT NULL REFERENCES snapshots(id) ON DELETE CASCADE,
    path        TEXT NOT NULL,
    side        TEXT NOT NULL CHECK (side IN ('old', 'new')),
    start_line  INT NOT NULL CHECK (start_line >= 1),
    end_line    INT NOT NULL CHECK (end_line >= start_line),
    author      TEXT NOT NULL,
    body        TEXT NOT NULL,
    resolved    BOOLEAN NOT NULL DEFAULT FALSE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX review_notes_snapshot_id_idx ON review_notes (snapshot_id, created_at);

CREATE TABLE publish_intents (
    id           TEXT PRIMARY KEY,
    run_id       TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    snapshot_id  TEXT NOT NULL REFERENCES snapshots(id) ON DELETE CASCADE,
    head_sha     TEXT NOT NULL,
    mode         TEXT NOT NULL CHECK (mode IN ('preview', 'advisory_check', 'review_comment')),
    state        TEXT NOT NULL CHECK (state IN ('previewed', 'pending', 'published', 'failed', 'superseded')),
    summary_body TEXT NOT NULL,
    inline_count INT NOT NULL DEFAULT 0,
    actor        TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX publish_intents_run_id_idx ON publish_intents (run_id, created_at);

-- +goose Down
DROP TABLE IF EXISTS publish_intents;
DROP TABLE IF EXISTS review_notes;
DROP TABLE IF EXISTS file_reviews;
DROP TABLE IF EXISTS finding_audits;
ALTER TABLE findings
    DROP COLUMN version,
    DROP COLUMN disposition_at,
    DROP COLUMN disposition_by,
    DROP COLUMN disposition_note,
    DROP COLUMN disposition,
    DROP COLUMN suppression_reason;
