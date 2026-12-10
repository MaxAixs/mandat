-- +goose Up
-- SEO description, tags and photo captions/authors; the texts are translated with the article.
ALTER TABLE news
    ADD COLUMN meta_description TEXT NOT NULL DEFAULT '',
    ADD COLUMN tags TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN cover_caption TEXT NOT NULL DEFAULT '',
    ADD COLUMN cover_author TEXT NOT NULL DEFAULT '',
    ADD COLUMN image_captions TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN image_authors TEXT[] NOT NULL DEFAULT '{}';

-- One empty caption and author per existing image, so the arrays stay aligned with image_urls.
UPDATE news
SET image_captions = array_fill(''::TEXT, ARRAY[cardinality(image_urls)]),
    image_authors  = array_fill(''::TEXT, ARRAY[cardinality(image_urls)])
WHERE cardinality(image_urls) > 0;

ALTER TABLE news
    ADD CONSTRAINT news_meta_description_check CHECK (char_length(meta_description) <= 300),
    ADD CONSTRAINT news_tags_max CHECK (cardinality(tags) <= 10),
    ADD CONSTRAINT news_image_captions_aligned CHECK (cardinality(image_captions) = cardinality(image_urls)),
    ADD CONSTRAINT news_image_authors_aligned CHECK (cardinality(image_authors) = cardinality(image_urls));

ALTER TABLE news_translations
    ADD COLUMN meta_description TEXT NOT NULL DEFAULT '',
    ADD COLUMN tags TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN cover_caption TEXT NOT NULL DEFAULT '',
    ADD COLUMN image_captions TEXT[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE news_translations
    DROP COLUMN image_captions,
    DROP COLUMN cover_caption,
    DROP COLUMN tags,
    DROP COLUMN meta_description;

ALTER TABLE news
    DROP CONSTRAINT IF EXISTS news_image_authors_aligned,
    DROP CONSTRAINT IF EXISTS news_image_captions_aligned,
    DROP CONSTRAINT IF EXISTS news_tags_max,
    DROP CONSTRAINT IF EXISTS news_meta_description_check,
    DROP COLUMN image_authors,
    DROP COLUMN image_captions,
    DROP COLUMN cover_author,
    DROP COLUMN cover_caption,
    DROP COLUMN tags,
    DROP COLUMN meta_description;
