-- +goose Up
-- Text format marker (existing rows stay plain and are converted on read) and the optional
-- article video caption, which is translated with the article.
ALTER TABLE news
    ADD COLUMN text_format TEXT NOT NULL DEFAULT 'plain',
    ADD COLUMN video_caption TEXT NOT NULL DEFAULT '',
    ADD CONSTRAINT news_text_format_check CHECK (text_format IN ('plain', 'html')),
    ADD CONSTRAINT news_video_caption_check CHECK (char_length(video_caption) <= 300);

ALTER TABLE news_translations
    ADD COLUMN text_format TEXT NOT NULL DEFAULT 'plain',
    ADD COLUMN video_caption TEXT NOT NULL DEFAULT '',
    ADD CONSTRAINT news_translations_text_format_check CHECK (text_format IN ('plain', 'html')),
    ADD CONSTRAINT news_translations_video_caption_check CHECK (char_length(video_caption) <= 300);

-- +goose Down
ALTER TABLE news_translations
    DROP CONSTRAINT IF EXISTS news_translations_video_caption_check,
    DROP CONSTRAINT IF EXISTS news_translations_text_format_check,
    DROP COLUMN video_caption,
    DROP COLUMN text_format;

ALTER TABLE news
    DROP CONSTRAINT IF EXISTS news_video_caption_check,
    DROP CONSTRAINT IF EXISTS news_text_format_check,
    DROP COLUMN video_caption,
    DROP COLUMN text_format;
