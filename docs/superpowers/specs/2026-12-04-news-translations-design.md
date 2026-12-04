# Site Languages and News Translations — Design

## Decisions (agreed with the user)

- The public site speaks three languages: **УКР** (`uk`, default), **РОС** (`ru`), **ENG** (`en`).
- Translated: news content (title, description, text) via the OpenAI API, and the site
  interface (menu, rubric names, buttons, headings, dates). The long static pages
  («Умови використання», «Правила роботи редакції», «Про нас», «Контакти», advertising
  pages) stay Ukrainian for now; only their header and footer follow the language.
- Translation runs **in the background**: saving an article never waits for OpenAI and
  never fails because of it.
- The language is part of the URL: Ukrainian has no prefix (`/news/<slug>`), the others
  use `/ru/...` and `/en/...`.
- The admin panel shows УКР / РОС / ENG tabs in the news editor: translations can be read
  and corrected by hand; a hand-corrected translation is never overwritten automatically.
- The admin panel itself stays Ukrainian.
- Translations go live without an editor's approval (the user's explicit choice; it
  overrides the «do not publish AI content automatically» default of `backend/AGENTS.md`
  §9). The editor can review and correct them in the admin tabs at any time.

## Terms

- **Original language** (`news.language`): the language the editor wrote the article in,
  chosen in the editor with three checkboxes-as-radio (УКР / РОС / ENG), exactly one
  selected. Default УКР.
- **Translation**: the article's title, description and text in one of the two other
  languages.

## Data

Migration `00020_news_translations.sql`:

- `news.language` accepts only `uk`, `ru`, `en` (all 41 current rows are `uk`; checked
  read-only), via `CHECK`.
- New table:

  ```sql
  CREATE TABLE news_translations (
      news_id     UUID NOT NULL REFERENCES news(id) ON DELETE CASCADE,
      lang        TEXT NOT NULL CHECK (lang IN ('uk', 'ru', 'en')),
      title       TEXT NOT NULL DEFAULT '',
      description TEXT NOT NULL DEFAULT '',
      text        TEXT NOT NULL DEFAULT '',
      status      TEXT NOT NULL CHECK (status IN ('pending', 'done', 'failed')),
      manual      BOOLEAN NOT NULL DEFAULT FALSE,
      attempts    INT NOT NULL DEFAULT 0,
      next_try_at TIMESTAMPTZ NOT NULL DEFAULT now(),
      error       TEXT NOT NULL DEFAULT '',
      updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
      PRIMARY KEY (news_id, lang)
  );
  CREATE INDEX idx_news_translations_queue ON news_translations (next_try_at) WHERE status = 'pending';
  CREATE INDEX idx_news_translations_title_trgm ON news_translations USING gin (title gin_trgm_ops);
  ```

- The migration inserts a `pending` row for both missing languages of every existing
  article, so the backlog (41 articles, ~24k characters) is translated once the worker runs.
  It only adds rows; no existing data changes. Down drops the table and the constraint.

The original stays in `news`; there is never a translation row for the original language.

## Translation lifecycle

| Event | Effect on the two translation rows |
|---|---|
| Article created | both rows `pending` |
| Original title/description/text or original language changed | non-manual rows reset to `pending` (`attempts = 0`); manual rows keep their text |
| Original language changed | the row for the new original language is deleted, a row for the old one is added `pending` |
| Admin edits a translation by hand | row = the given text, `status = done`, `manual = true` |
| Admin clicks «Перекласти знову» | row `pending`, `manual = false`, `attempts = 0` |
| Article deleted | rows deleted (cascade) |

Drafts are translated too, so a draft is ready in all languages when published.

## Worker (backend)

`service.TranslationService` with a background loop started from `main.go` next to the
other jobs (same `background.Go` pattern and shutdown wait):

- Every `translation.poll_interval` (default 10s), and immediately after an article save
  (a non-blocking signal on a channel), it claims up to `translation.batch` (default 4)
  rows: `status = 'pending' AND next_try_at <= now()`, ordered by `next_try_at`, with
  `FOR UPDATE SKIP LOCKED` (safe with several API instances); claiming moves
  `next_try_at` forward by the request timeout so a crashed worker's rows come back.
- For each row it loads the original article and asks the translator for
  `{title, description, text}` in the target language.
- Success: writes the text, `status = done`, `error = ''` — **only if the original has not
  changed since the claim and the row is still non-manual** (compare `news.updated_at`
  and `manual` in the `UPDATE ... WHERE`); otherwise the result is discarded.
- Failure: `attempts + 1`, `next_try_at = now() + backoff` (1 min, 5 min, 30 min after the
  1st, 2nd, 3rd failed try); the 4th failure sets `status = failed`. A refusal that cannot
  succeed on retry (400/401/403/404/422) fails at once. The stored reason is a fixed
  Ukrainian phrase («Сервіс перекладу відхилив запит» / «Сервіс перекладу недоступний»),
  never provider details.
- Staleness: every row stores `source_hash` (md5 of the original language, title,
  description and text, computed in SQL). The article save compares it in the same
  transaction; claim returns it and complete/retry/fail apply only while it still matches.
- No API key configured: the loop does not start, rows stay `pending`, one warning is logged
  at startup. The public site falls back to the original (below).

### OpenAI client

`internal/translator/openai` implements the service-owned `Translator` interface:

```go
type Translator interface {
    Translate(ctx context.Context, from, to string, in TranslationText) (TranslationText, error)
}
```

- Same stack as `tgbot_news_collector`: `github.com/openai/openai-go` (v1.12), Responses API
  (`client.Responses.New`), strict JSON-schema text format with `title`, `description`,
  `text`; the response must have status `completed`.
- Instructions: a news translator (keep names, numbers, quotes, paragraph breaks; no
  additions or omissions; place and rubric names in their standard target-language form).
- Timeout `translation.request_timeout` (default 60s). 429 and 5xx are retryable (handled by
  the worker backoff); 400/401/403 fail the row at once with a clear error.
- Output validated: all three fields present; empty output for a non-empty input is an error.

### Config

```yaml
translation:
  model: gpt-5.6-luna        # the model tgbot_news_collector uses
  poll_interval: 10s
  batch: 4
  request_timeout: 60s
```

`OPENAI_API_KEY` comes only from the environment (like the other secrets), never from the
file or logs; locally it is the key of `tgbot_news_collector` (copied into `backend/.env`
by the user's decision). `docker-compose.yaml` passes it to the app; `.env.example` gets
an empty placeholder.

## Backend API

### Public

Every public news endpoint takes `lang=uk|ru|en` (default `uk`; anything else is `400`):
`GET /api/news`, `/api/news/home`, `/api/news/hero`, `/api/news/search`, `/api/news/:slug`.

- When `lang` is the original language, the original is returned.
- Otherwise the `done` translation is returned; when it is missing, `pending` or `failed`,
  the **original** is returned (the site never shows empty cards).
- Responses gain `lang`: the language the returned text is actually in, so the frontend
  can mark fallback content with the right `lang` attribute.
- Search matches the title in the requested language, falling back to the original title
  for articles without a `done` translation in that language.

The repository reads translations with a `LEFT JOIN news_translations t ON t.news_id = n.id
AND t.lang = $lang AND t.status = 'done'` and `COALESCE` per field — one query per list,
no N+1.

### Admin

- `GET /api/admin/news/:slug` adds
  `translations: { "<lang>": { title, description, text, status, manual, error } }` for the
  two non-original languages.
- `GET /api/admin/news` list items carry the same `translations` object (the list already
  carries the full original text, so the translations travel the same way).
- `PUT /api/admin/news/:slug/translations/:lang` `{title, description, text}` — manual
  edit (same validation limits as the original; `lang` must not be the original language).
- `POST /api/admin/news/:slug/translations/:lang/retranslate` — reset to `pending`.
- Same auth and roles as the other admin news routes.

## Frontend — public site

### Routing and language state

- Routes are declared once and mounted three times: without a prefix (`uk`) and under
  `/ru` and `/en`. `/admin` and `/admin/login` stay unprefixed and Ukrainian.
- `LanguageProvider` derives the language from the URL prefix; `useLang()` returns it,
  and `useLocalizedPath()` turns `/news/x` into `/ru/news/x` for the current language.
  Every internal public link goes through it.
- `<html lang>` follows the language.
- No automatic redirect by browser language; Ukrainian is the default at `/`.

### Switcher

`УКР · РОС · ENG` in the header (next to the search magnifier, visible on mobile and
desktop). It keeps the current path and query and swaps only the prefix
(`/ru/news/x?q=1` → `/en/news/x?q=1`). The active language is highlighted.

### Interface strings

- `src/i18n/uk.ts`, `ru.ts`, `en.ts` with one typed dictionary (`ru` and `en` must have
  every key of `uk`, enforced by the type). Covers the header menu, rubric names, footer
  link titles, home/feed/category/article/search page labels, empty and error states,
  button labels, `document.title` texts.
- Rubric values stay Ukrainian in the API and the URL; only their labels are translated.
- Dates and numbers are formatted with `uk-UA`, `ru-RU` or `en-GB`.
- The translation texts for `ru` and `en` are written once by the primary session and
  reviewed by the user.

### API calls

The public API helpers take the language and send `lang=` for `ru` and `en`; Ukrainian is
the API default and is not sent, so existing URLs stay the same. The hooks pass `useLang()`.
Content with `lang` different from the page language gets a matching `lang` attribute.

## Frontend — admin

- The language select becomes a row of three checkboxes УКР / РОС / ENG acting as one
  choice («Мова оригіналу»).
- The editor gets tabs УКР / РОС / ENG. The original-language tab holds the current form.
  The other two show title, description and text of the translation, its status
  («Перекладається…», «Готово», «Помилка: …», «Відредаговано вручну») and buttons
  «Зберегти переклад» and «Перекласти знову». For a new, unsaved article the translation
  tabs are disabled with the hint «Переклад з'явиться після збереження».
- While a translation is `pending`, the open editor re-fetches the article every 5s.
- The news list shows two small badges (РОС, ENG) with the translation status.

## Testing

- Backend unit: lifecycle rules (create, original change, manual edit, retranslate,
  language change), worker claim/success/stale-discard/backoff/failed, OpenAI client
  (request shape, JSON parsing, 4xx vs 429/5xx, missing fields) against `httptest`,
  `lang` fallback in public handlers, admin translation endpoints, config (`OPENAI_API_KEY`
  from env only).
- Repository integration (needs DB permission): migration and backfill rows,
  `COALESCE` fallback, search by translated title, `SKIP LOCKED` claim, cascade delete.
- Frontend: language from the URL prefix, localized links, switcher keeps path and query,
  dictionary completeness, `lang=` sent by every public API call, admin original-language
  checkboxes, translation tabs (status, manual save, retranslate, disabled when new).

## Cost

Billed to the OpenAI account of the key: the backlog is ~41 articles × 2 languages;
afterwards 2 requests per new article and per change of the original.
