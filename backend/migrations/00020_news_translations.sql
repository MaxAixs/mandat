-- +goose Up
-- Site languages: an article is written in one of them, the other two are translated.
-- The migration only adds a constraint, a table and pending rows; no data changes.
ALTER TABLE news
    ADD CONSTRAINT news_language_check CHECK (language IN ('uk', 'ru', 'en'));

CREATE TABLE news_translations (
    news_id     UUID NOT NULL REFERENCES news (id) ON DELETE CASCADE,
    lang        TEXT NOT NULL CHECK (lang IN ('uk', 'ru', 'en')),
    title       TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    text        TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL CHECK (status IN ('pending', 'done', 'failed')),
    manual      BOOLEAN NOT NULL DEFAULT FALSE,
    -- source_hash is the md5 of the original the text was made from (see news_source_hash).
    source_hash TEXT NOT NULL DEFAULT '',
    attempts    INT NOT NULL DEFAULT 0,
    next_try_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    error       TEXT NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (news_id, lang)
);

CREATE INDEX idx_news_translations_queue ON news_translations (next_try_at) WHERE status = 'pending';
CREATE INDEX idx_news_translations_title_trgm ON news_translations USING gin (title gin_trgm_ops);

INSERT INTO news_translations (news_id, lang, status)
SELECT n.id, l.lang, 'pending'
FROM news n
CROSS JOIN (VALUES ('uk'), ('ru'), ('en')) AS l (lang)
WHERE l.lang <> n.language;

-- +goose Down
DROP TABLE IF EXISTS news_translations;
ALTER TABLE news DROP CONSTRAINT IF EXISTS news_language_check;
