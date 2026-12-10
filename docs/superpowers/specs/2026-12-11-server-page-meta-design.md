# Server-Rendered Page Meta — Design

Link-preview bots (Telegram, Facebook, Viber, X) and the first crawl pass read only the HTML the
server sends; they do not run the SPA. Today every URL returns the same `index.html` with the site
title, so a shared article shows no headline, description or photo. The Go backend now serves the
built frontend and writes the article's tags into `index.html` before sending it.

Decisions taken with the user:

- The Go backend serves the site (one container); no nginx or CDN in front for now.
- The domain is not bought yet: it is a setting (`site.base_url`). Until it is set, the absolute
  tags (`og:url`, `canonical`, `hreflang`) are left out; title, description and image still work.

## Serving

Config section `site` (env overrides `SITE_DIR`, `SITE_BASE_URL`):

| Key | Meaning |
|---|---|
| `dir` | Directory of the built frontend (`frontend/dist`). Empty: the server stays API-only, as before. |
| `base_url` | Public origin, e.g. `https://mandat.ua`, no path. Empty: absolute tags are skipped. |

With `dir` set, `index.html` is read once at startup (a missing file stops startup) and every
request no route matches goes to the site handler:

1. `/api/*` and `/health/*`, and any method other than GET/HEAD: plain 404, as before.
2. An existing file under `dir` (not `index.html`): served as is. `/assets/*` (hashed by Vite) is
   cached for a year (`immutable`), other files for 5 minutes.
3. `/news/<slug>`, `/ru/news/<slug>`, `/en/news/<slug>`: the article page (below).
4. Anything else: `index.html` unchanged, status 200 (the SPA renders its own pages).

HTML responses carry `Cache-Control: no-cache` and a page CSP that replaces the API's
`default-src 'none'`: scripts only from the site plus the SHA-256 hashes of the inline scripts of
`index.html` (computed at startup, so the theme script keeps working), images and media from any
https origin, frames from the YouTube-nocookie and Vimeo players, `connect-src 'self'` plus the
origin of `storage.endpoint` (the admin uploads videos and photos straight to R2).

## Article page

`NewsService.GetPublishedPage(slug, lang)` returns the localized published article (same rules as
`GetPublishedBySlug`, old slugs included) and the languages that have a text of their own: the
original and every translation with status `done`, in site order (ua, ru, en).

- Not found: `index.html` with `<meta name="robots" content="noindex">`, status 404.
- Requested slug is an old one: `301` to the current slug in the same language.
- Other errors: `index.html` unchanged, status 200 (the service has logged the failure).

Tags written in place of the `<title>` of `index.html`, and `<html lang>` set to the language of
the text shown:

| Tag | Value |
|---|---|
| `<title>` | `<title> — МАНДАТ` (same as the frontend hook) |
| `description`, `og:description` | `meta_description`, else the short description |
| `og:title` | article title |
| `og:type` | `article`; `article:published_time`, `article:modified_time` |
| `og:image`, `twitter:card` | cover URL (`summary_large_image`); `summary` without a cover |
| `og:locale` | `uk_UA`, `ru_RU`, `en_GB` |
| `og:site_name` | `МАНДАТ` |
| `canonical`, `og:url` | the page in the language of the text shown (base URL needed) |
| `hreflang` | one per language with its own text, plus `x-default` (ua, else the original); only when there are two or more |

A page in a language whose translation is not done shows the original text; its canonical points
at the original-language page so the two are not indexed as duplicates.

## Frontend

`vite.config.ts` `base` changes from `'./'` to `'/'`: with relative asset URLs a page opened at
`/news/<slug>` would load `/news/assets/*.js` and break.

## Out of scope

Building the frontend into the backend image (Dockerfile / CI change), `sitemap.xml`, `robots.txt`,
meta tags for category and static pages, server-side rendering of the article text.
