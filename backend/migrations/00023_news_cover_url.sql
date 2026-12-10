-- +goose Up
-- The article image column holds the cover; name it after it, next to cover_caption and cover_author.
ALTER TABLE news RENAME COLUMN image_url TO cover_url;

-- +goose Down
ALTER TABLE news RENAME COLUMN cover_url TO image_url;
