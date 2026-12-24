# Indexing readiness: analytics tag, site icon, language pages, compression

Date: 2026-12-23. From the indexing audit of the live site; the user asked for the high-priority fixes and the Google tag.

## Decisions

- **Google tag** `GTM-WDCN5PLM`, exactly as Google Analytics shows it, right after `<head>` in `frontend/index.html`.
- **CSP** of the site pages (`internal/transport/http/site/shell.go`): `script-src` also allows `https://*.googletagmanager.com`;
  `connect-src` also allows `https://*.googletagmanager.com https://*.google-analytics.com https://*.google.com`
  (Google's CSP guide, Analytics without Ads features).
  The order is `'self'`, these hosts, then the inline script hashes (scripts) or the upload origins (connect).
- **Site icon** from the Telegram channel avatar: `public/favicon.ico`, `icon-192.png`, `apple-touch-icon.png`, linked in `index.html`.
- **Translated routes** are those whose page the frontend translates: home, the six rubrics, `news`, `search`. Under `/ru` and `/en`
  `site.PageMeta` returns a title and description in that language. For every language of such a route the meta has
  `Alternates` uk, ru, en and `x-default` (the unprefixed address), absolute, only when a base URL is known.
  English titles end with `— Mandat`, Russian ones with `— МАНДАТ`.
- **Untranslated routes** (`rules`, `advertising` and its pages, `contacts`, `about`, `editorial-policy`) show Ukrainian text in every
  language: `/ru` and `/en` get the Ukrainian title and description, `Lang` uk, the Ukrainian canonical address and no alternates.
- **Sitemap:** translated static routes (without search) in three languages, untranslated ones only in Ukrainian. Articles as before.
- **Compression** in the application, because CI does not ship the Caddyfile: a request with `Accept-Encoding: gzip` (and not `q=0`)
  gets gzip for site pages, `robots.txt`, both sitemaps and built files under `/assets/` ending in `.js`, `.css` or `.svg`.
  Those responses carry `Vary: Accept-Encoding` whether compressed or not. A request with `Range` gets the file as it is.
  Status codes, `Content-Type`, `Cache-Control` and CSP stay as they are. API responses are not touched.
