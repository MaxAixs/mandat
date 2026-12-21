# Article Browser Tab Title — Design

An article can set its own browser-tab title separately from the article headline. Today the tab
title is always `«<article title> — МАНДАТ»`; the new optional `tab_title` overrides it.

Decisions taken with the user (2026-12-20):

- The field is per article language, like title, description and SEO description: the original
  has `news.tab_title`, each translation has `news_translations.tab_title`.
- Empty field keeps the current behaviour: `«<article title> — МАНДАТ»` in that language.
- A non-empty field is used as-is, without appending `« — МАНДАТ»`.
- It affects the browser tab on the article page and the server-rendered `<title>`/Open Graph
  page tags; `og:title` stays the article headline.

## Data model

Migration `00025_news_tab_title.sql`, additive only:

| Table | Column | Type | Notes |
|---|---|---|---|
| `news` | `tab_title` | `TEXT NOT NULL DEFAULT ''` | ≤ 120 chars (check) |
| `news_translations` | `tab_title` | `TEXT NOT NULL DEFAULT ''` | ≤ 120 chars (check) |

## Validation

`MaxTabTitleLen = 120` runes in the service and the same limit in the frontend editor/translation
panel. The value is trimmed; a longer value fails with field `tab_title`.

## Translations

- `tab_title` is part of `TranslationText`, translated by the automatic translator with the other
  text fields and editable in the translation panel; an empty source stays empty.
- `sourceHashSQL` includes `n.tab_title`, so changing it re-queues automatic translations.
- Localized reads use `COALESCE(t.tab_title, n.tab_title)`: a done translation owns its own value
  (empty means fall back to that language's article title); without a done translation the
  original value is used with the original text.

## API

- Admin request/response and public article detail gain `tab_title` (string, may be empty).
- Translation request/response gain `tab_title`.
- Multipart admin form accepts `tab_title` like the JSON body.

## Frontend

- Editor: «ЗАГОЛОВОК ВКЛАДКИ» input under «ЗАГОЛОВОК»; placeholder explains the fallback.
- Translation panel: the same field per language.
- `useDocumentMeta(title?, description?, tabTitle?)` uses the trimmed `tabTitle` when non-empty,
  else `«<title> — МАНДАТ»`; `Article` passes `article.tabTitle`.
- Public article mapping exposes `tabTitle` when `tab_title` is non-empty.

## Out of scope

Changing `og:title`, per-page tab titles for non-article pages, and building the frontend into the
backend image.
