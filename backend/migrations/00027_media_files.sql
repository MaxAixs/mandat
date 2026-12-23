-- +goose Up
-- Photos kept by the server while the cloud storage is unavailable; moved there in the background.
CREATE TABLE media_files (
    key          TEXT PRIMARY KEY,
    content_type TEXT NOT NULL,
    data         BYTEA NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Stored files still to be removed from the cloud: a deletion must survive its outage.
CREATE TABLE media_deletions (
    key        TEXT PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE media_deletions;
DROP TABLE media_files;
