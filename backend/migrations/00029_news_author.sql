-- +goose Up
-- Optional name of the person who wrote the article; never translated.
ALTER TABLE news
    ADD COLUMN author TEXT NOT NULL DEFAULT '',
    ADD CONSTRAINT news_author_check CHECK (char_length(author) <= 100);

-- +goose Down
ALTER TABLE news
    DROP CONSTRAINT IF EXISTS news_author_check,
    DROP COLUMN author;
