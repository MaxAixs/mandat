-- +goose Up
-- Optional browser tab title per language; empty falls back to the article title and site name.
ALTER TABLE news
    ADD COLUMN tab_title TEXT NOT NULL DEFAULT '',
    ADD CONSTRAINT news_tab_title_check CHECK (char_length(tab_title) <= 120);

ALTER TABLE news_translations
    ADD COLUMN tab_title TEXT NOT NULL DEFAULT '',
    ADD CONSTRAINT news_translations_tab_title_check CHECK (char_length(tab_title) <= 120);

-- +goose Down
ALTER TABLE news_translations
    DROP CONSTRAINT IF EXISTS news_translations_tab_title_check,
    DROP COLUMN tab_title;

ALTER TABLE news
    DROP CONSTRAINT IF EXISTS news_tab_title_check,
    DROP COLUMN tab_title;
