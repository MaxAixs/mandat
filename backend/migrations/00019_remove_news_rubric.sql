-- +goose Up
-- The «Новини» rubric is retired: the home page leads with the newest category main event.
-- Known articles move by topic, anything else falls back to «Регіональні новини». Moved
-- articles lose the main-event flag so they never clash with the target rubric's main event.
UPDATE news SET category = 'Міжнародні новини', main_event = FALSE
WHERE category = 'Новини'
  AND slug = 'prezydent-fynliandyy-zaiavyl-chto-zvonok-putynu-hotovyly-sovmestno-s-ukraynoi';

UPDATE news SET category = 'Регіональні новини', main_event = FALSE
WHERE category = 'Новини';

ALTER TABLE news DROP CONSTRAINT IF EXISTS news_category_check;

ALTER TABLE news
    ADD CONSTRAINT news_category_check
    CHECK (category IN ('Міжнародні новини', 'Спорт', 'Інтерв''ю', 'Економіка', 'Політика', 'Регіональні новини'));

-- +goose Down
-- Moved articles stay in their new rubrics; only the constraint accepts «Новини» again.
ALTER TABLE news DROP CONSTRAINT IF EXISTS news_category_check;

ALTER TABLE news
    ADD CONSTRAINT news_category_check
    CHECK (category IN ('Новини', 'Міжнародні новини', 'Спорт', 'Інтерв''ю', 'Економіка', 'Політика', 'Регіональні новини'));
