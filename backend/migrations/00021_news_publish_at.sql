-- +goose Up
-- publish_at is when a scheduled draft goes live; publication clears it.
ALTER TABLE news ADD COLUMN publish_at TIMESTAMPTZ NULL;
ALTER TABLE news
    ADD CONSTRAINT news_publish_at_check CHECK (publish_at IS NULL OR status = 'draft');
CREATE INDEX idx_news_publish_at ON news (publish_at) WHERE publish_at IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_news_publish_at;
ALTER TABLE news DROP CONSTRAINT IF EXISTS news_publish_at_check;
ALTER TABLE news DROP COLUMN publish_at;
