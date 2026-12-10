# Article SEO, Tags and Photo Credits — Design

Four additions to the article and its editor:

1. The article page sets the tab title to «<title> — МАНДАТ» and `<meta name="description">`.
2. An optional SEO description in the editor; the meta description is that text, or the short
   description when it is empty.
3. Tags at the end of the article; a tag links to the search page with that word.
4. Every photo (the cover and each extra image) has an optional caption and an optional author.

Decisions taken with the user:

- The SEO description, the tags and the photo captions are translated with the article
  (OpenAI queue, hand-editable in the translation panel). Photo authors are names: never translated.
- Search finds an article when the query is in its title **or equals one of its tags**.

## Data model

Migration `00022_news_seo_tags_captions.sql`, additive only:

| Table | Column | Type | Notes |
|---|---|---|---|
| `news` | `meta_description` | `TEXT NOT NULL DEFAULT ''` | ≤ 300 chars (check) |
| `news` | `tags` | `TEXT[] NOT NULL DEFAULT '{}'` | ≤ 10 tags (check) |
| `news` | `image_caption` | `TEXT NOT NULL DEFAULT ''` | cover caption |
| `news` | `image_author` | `TEXT NOT NULL DEFAULT ''` | cover author |
| `news` | `image_captions` | `TEXT[] NOT NULL DEFAULT '{}'` | aligned with `image_urls` |
| `news` | `image_authors` | `TEXT[] NOT NULL DEFAULT '{}'` | aligned with `image_urls` |
| `news_translations` | `meta_description` | `TEXT NOT NULL DEFAULT ''` | |
| `news_translations` | `tags` | `TEXT[] NOT NULL DEFAULT '{}'` | |
| `news_translations` | `image_caption` | `TEXT NOT NULL DEFAULT ''` | |
| `news_translations` | `image_captions` | `TEXT[] NOT NULL DEFAULT '{}'` | |

Existing articles get `image_captions` / `image_authors` filled with one empty string per existing
image, so a check `cardinality(image_captions) = cardinality(image_urls)` (same for authors) holds.
No existing value is changed or removed.

Limits (service validation, mirrored in the frontend): SEO description ≤ 300 chars (the editor
shows a counter and recommends ≤ 160); up to 10 tags, each 1–40 chars, trimmed, duplicates
dropped case-insensitively, `#` and commas not allowed; caption ≤ 300 chars; author ≤ 100 chars.

## Translations

- `sourceHashSQL` also covers `meta_description`, `tags` and the captions, so changing any of them
  re-queues the automatic translations; manual rows stay as they are.
- The translator input/output schema gains `meta_description`, `tags` (array), `image_caption`
  and `image_captions` (array, same order as the images). The model keeps empty entries empty and
  the array lengths unchanged; a result with a wrong length is a retryable error.
- The hash formula changes, so an article's automatic translations run once more on its next save.
- Localized reads take `COALESCE(t.<field>, n.<field>)` for the four translated fields, as for
  title/description/text. Authors always come from `news`.
- A translation saved by hand carries all translated fields and one caption per current image.
  If the original later gains or loses images, the translated captions no longer match and the
  original captions are shown instead until the translation is saved again.

## Search

`SearchPublished` matches `COALESCE(t.title, n.title) ILIKE '%q%'` **or** an exact case-insensitive
match of `q` against `COALESCE(t.tags, n.tags)` — so a tag click on a Russian page searches the
Russian tags. Tags are few per article; no index is added now.

## API

Admin request `NewsRequest`, all new keys optional:

```json
{
  "meta_description": "…",
  "tags": ["Технології", "Космос", "NASA"],
  "image_caption": "…", "image_author": "…",
  "images": [{ "url": "…", "caption": "…", "author": "…" }]
}
```

`images` changes from a list of strings to a list of objects. This is an explicit contract change:
the admin frontend is its only client and changes in the same release. A missing `images` key
still keeps the current images. Admin responses mirror the same shape, and translations in the
admin response gain the translated fields.

The translation endpoint body gains `meta_description`, `tags`, `image_caption` and `image_captions`.

Public article response gains `meta_description` (raw, may be empty), `tags`, `image_caption`,
`image_author`, and `images` as `{url, caption, author}` objects. List endpoints are unchanged.

## Frontend

- **Article page**: on load `document.title = "<title> — МАНДАТ"`; `<meta name="description">` is
  created or updated with `meta_description || description`. Both are restored when leaving the
  page. Note: this works for Google (it renders JS) but not for link-preview bots that do not run
  JS (Telegram, Facebook); that needs prerendering and is out of scope.
- **Tags**: after the text and source, a row of outlined uppercase pills as in the mockup; each is
  a link to the localized `/search?q=<tag>`. No row when there are no tags.
- **Photos**: cover and inline images render as `<figure>` with a `<figcaption>` under the image:
  the caption, then «Фото: <author>» (dictionary-translated label). Nothing when both are empty.
  The caption becomes the image `alt` when present; the full-screen viewer shows it too.
- **Editor** (`NewsEditorDialog`):
  - «SEO-опис» textarea with a counter and the hint «Якщо порожньо — використовується короткий опис».
  - «Теги» input: Enter or comma adds a chip, × removes it, limit 10.
  - Cover: «Підпис» and «Автор фото» inputs under the cover URL field.
  - `NewsImagesField`: each image row gets «Підпис» and «Автор» inputs.
- **Translation panel**: editable SEO description, tags and captions for the selected language
  (authors are not shown there).

## SEO checks before publishing

Added after the first review with the user.

| Check | Rule | Effect |
|---|---|---|
| SEO description filled | not empty | blocks publishing |
| SEO description length | ≤ 160 characters | blocks publishing |
| Title unique | no other article with the same title | blocks publishing |
| SEO description unique | no other article with the same SEO description | blocks publishing |

- "Publishing" means saving with status `published` or with `publish_at` (scheduling). A plain
  draft can be saved with problems. The editor only publishes or schedules, so in practice it
  cannot save until the blocking problems are fixed; this also applies when an older article
  without an SEO description is edited.
- Uniqueness compares the originals of **all other** articles (drafts and scheduled included),
  ignoring case and repeated whitespace. Translations are not compared. There is no unique index
  (drafts may repeat), so two simultaneous saves can still both pass.
- Backend: `NewsRepository.FindSEODuplicates(ctx, excludeID, title, metaDescription)`; the service
  checks it in `Create`/`Update` when publishing and returns validation errors on `title` /
  `meta_description`. `POST /api/admin/news/seo-check` with `{ "title", "meta_description", "slug" }`
  (slug of the edited article, empty for a new one) answers
  `{ "title_taken": bool, "meta_description_taken": bool }` for the live check.
- Editor: an «SEO-перевірка» block lists the five checks with ok / warning / error state,
  re-checking uniqueness 400 ms after typing stops. The submit button is disabled while a blocking
  check fails. The «empty means the short description is used» hint goes away; the public page
  still falls back to the short description for older articles.
- The storage cap of the SEO description stays 300 characters, so a longer draft can be saved.

## Search query length

Tags are up to 40 characters, so the search query limit is raised from 20 to 40 (backend
`MaxSearchQueryLen`, frontend search inputs); otherwise a click on a long tag fails.

## Out of scope

Open Graph / Twitter tags and server-side prerendering, a tag index or tag pages, tag
autocomplete, captions for the video.
