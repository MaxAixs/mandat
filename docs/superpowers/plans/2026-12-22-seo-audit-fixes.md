# SEO audit fixes

## Scope

Close the open items from the MANDAT SEO audit of 2026-12-22:

1. Serve `/robots.txt` as `text/plain` with a sitemap reference and serve a dynamic
   `/sitemap.xml` with every public page and every published article in each available
   language (new article appears, deleted article disappears).
2. Return HTTP 404 for unknown site routes, not `200 index.html`; return 503 when the
   article lookup fails temporarily instead of serving the plain shell as 200.
3. Mark the missing/unknown page with `noindex`, keep the SPA rendering and add a
   frontend not-found route with a link home.
4. Add server-rendered `NewsArticle` JSON-LD to article pages.
5. Give static public pages server-rendered title, description, canonical and Open Graph
   tags; mark `/admin` and `/admin/login` as `noindex`.

## Design

- Backend `internal/transport/http/site`:
  - `PageMeta(baseURL, lang, route)` returns meta for known static routes and admin;
    unknown routes return false.
  - `ParseLangPath(path)` extracts language prefix (`/ru`, `/en`) and route.
  - `Robots(baseURL)` and `Sitemap(baseURL, entries)` build the service files.
  - `Meta.JSONLD` is written as `<script type="application/ld+json">`; `ArticleMeta`
    fills it with a schema.org `NewsArticle` object.
- Repository/service: `ListPublishedSitemap` returns slug + available languages of
  every published article. `models.SitemapArticle` is the shared type.
- `SiteHandler.Fallback` handles robots, sitemap, built files, article path, static
  route (meta or 404), with `503` when the article lookup fails.
- Frontend: add `NotFound` page and a wildcard route.
- No SSR for the feed in this change; Google can render the SPA and the audit asks to
  confirm that in Search Console.

## Tests

Written first by `test-author`: site package unit tests, handler site tests with a fake
service, and frontend not-found test if applicable. Existing site tests are updated for
the new status codes and rendered static meta.
