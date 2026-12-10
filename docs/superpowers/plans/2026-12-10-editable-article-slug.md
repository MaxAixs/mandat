# Editable Article Slug — Plan

The editor sets the article link (slug) in the admin panel. An empty field means "derive it from
the title" (create) or "keep the current one" (update); the placeholder shows the derived slug.
Requirement source (editorial): the link holds a keyword from the first 100 words of the page,
words are transliterated and joined with dashes, no `?`, `=` or other symbols, **no digits**.

## Decisions

- Slug format: `^[a-z]+(-[a-z]+)*$`, at most 100 characters (`MaxSlugLen`). No digits anywhere.
- Default slug: `slugify(title)` with digits turned into word breaks (`Бюджет 2026 ухвалено` →
  `biudzhet-ukhvaleno`), apostrophes dropped (`Інтерв'ю` → `interviu`), cut to 100 at a whole word.
  A title that yields no letters is a validation error on `title` unless a slug is given.
- Editable at any time. A replaced slug is kept in history; the public article endpoint resolves
  an old slug to the article, and the site replaces the URL with the current one.
- A slug already used by another article (current or historical) is a validation error on
  `slug` («Таке посилання вже є»). No more automatic `-2`, `-3` suffixes.
- Keyword rule: warning only, in the admin panel (no backend check).
- The 2 existing slugs with digits stay as they are until an editor changes them.
- R2 keys keep using the slug at upload time; already stored objects are not renamed.
- `backend/AGENTS.md` §10 ("the slug is fixed at creation and never changes") is updated.

## Backend

### Migration `00024_news_slug_history.sql`

```sql
CREATE TABLE news_slug_history (
    slug       TEXT PRIMARY KEY,
    news_id    UUID NOT NULL REFERENCES news(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX news_slug_history_news_id_idx ON news_slug_history (news_id);
```

### Service (`internal/service`)

- `NewsInput.Slug string` — requested slug, trimmed; empty = default.
- `validateSlug(slug)` → `errs.NewValidationError("slug", ...)` for format/length.
- `slugify` drops digits (shared by default slug and the admin preview contract).
- Create: `slug = input.Slug` or `slugify(title)`; `insertWithUniqueSlug` is replaced by a single
  insert; `errs.ErrConflict` on the slug → validation error on `slug`.
- Update: empty `input.Slug` keeps `existing.Slug`; a different slug is checked for availability
  and saved; the repository moves the old slug into history in the same transaction (and drops
  the new slug from this article's history if it was an old one).
- Public `GetPublishedBySlug`: a miss on `news.slug` falls back to `news_slug_history`; the response
  carries the current slug. Views resolve old slugs the same way.
- `CheckSEO` also reports `Slug` availability (`SEODuplicates.Slug`).

### Repository (`internal/repository/postgres`)

- `Update` writes `slug`, inserts the previous slug into `news_slug_history` (`ON CONFLICT DO NOTHING`),
  deletes the new slug from history when it belonged to this article.
- Slug availability: unique among `news.slug` and other articles' `news_slug_history.slug`;
  a unique-violation maps to `errs.ErrConflict`.
- `GetLocalizedBySlug` / `RecordView` / `FindSEODuplicates` resolve history.

### HTTP

- `NewsRequest.Slug` (`json:"slug"`, also multipart field `slug`).
- `SEOCheckRequest.NewSlug` (`json:"new_slug"`); response gains `slug` (taken).

## Frontend

- `NewsFormValues.slug`; editor field «Посилання (slug)» under the title.
  - Placeholder: `slugify(title)` live (TS port of the backend table without digits); on edit the
    field is prefilled with the current slug.
  - Client validation mirrors the backend format; error from the backend shown under the field.
  - Availability via `/seo-check` (`new_slug`), debounced like the title check.
  - Warning (non-blocking) when no slug word matches a transliterated word among the first 100
    words of title + description + text.
- Public article page: when the API returns a different `slug` than the URL, `navigate` with
  `replace` to `/news/<current slug>` (keeps language prefix).

## Tests (written by the primary agent: `test-author` hit its usage limit)

1. Service: default from title drops digits; explicit slug accepted; format errors (digits,
   uppercase, `?`, `=`, double dash, leading/trailing dash, > 100 chars, Cyrillic); taken slug →
   validation `slug` on create and update; update with empty slug keeps it; update with new slug
   saves it; public read by old slug returns the article with the current slug.
2. Repository integration (throwaway DB only): history row on change, reuse of own old slug,
   conflict with another article's old slug, cascade on delete, read and views by old slug.
3. Handler: `slug` maps from JSON and multipart; seo-check `new_slug`.
4. Frontend: TS `slugify` matches the backend cases; placeholder follows the title; validation
   messages; availability error; keyword warning; article page redirects old slug.

## Verification

`go vet ./...`, `go test ./...` (service/handler need the SEO-WIP fakes), frontend `tsc`, lint,
`npm test`; manual: change a slug in the admin, open the old link → lands on the new URL.
