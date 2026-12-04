-- +goose Up
ALTER TABLE news ADD COLUMN hero BOOLEAN NOT NULL DEFAULT FALSE;
CREATE UNIQUE INDEX idx_news_single_published_hero
    ON news (status)
    WHERE status = 'published' AND hero = TRUE;

-- +goose Down
DROP INDEX IF EXISTS idx_news_single_published_hero;
ALTER TABLE news DROP COLUMN hero;
