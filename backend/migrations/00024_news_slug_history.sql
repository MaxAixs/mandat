-- +goose Up
-- Slugs an article used before; old links keep opening the article under its current slug.
CREATE TABLE news_slug_history (
    slug       TEXT PRIMARY KEY,
    news_id    UUID NOT NULL REFERENCES news(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_news_slug_history_news_id ON news_slug_history (news_id);

-- +goose Down
DROP TABLE news_slug_history;
