-- +goose Up
-- «На головній» is retired: the first home card is now the newest category main news.
DROP INDEX IF EXISTS idx_news_single_published_featured;
ALTER TABLE news DROP COLUMN featured;

-- +goose Down
ALTER TABLE news ADD COLUMN featured BOOLEAN NOT NULL DEFAULT FALSE;
CREATE UNIQUE INDEX idx_news_single_published_featured
    ON news (status)
    WHERE status = 'published' AND featured = TRUE;
