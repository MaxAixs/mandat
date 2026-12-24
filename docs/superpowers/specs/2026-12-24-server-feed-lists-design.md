# Server-rendered article lists on the home, feed and rubric pages

Date: 2026-12-24. Without JavaScript these pages have an empty `<div id="root">`: no text and no links to articles.
Article pages already carry their text; this does the same for the pages that list articles. Backend only.

## Decisions

- **Pages:** home (`/`), `/news` and the six rubrics, each also under `/ru` and `/en`. Every other page keeps an empty root.
- **Data:** `NewsService.ListPublished`, page 1, `service.DefaultPageLimit` (20) articles, in the page language.
  Home and `/news` pass an empty category (all articles, newest first), a rubric passes its own.
- **`site.FeedCategories`** (`map[string]models.Category`, `site/pages.go`): the route of every such page and its rubric, empty for home and `news`.
  `international` is `CategoryAnalytics`, `sport` is `CategoryInsides`, `interview` is `CategoryImportant`.
- **`site.FeedBody(meta Meta, items []*models.News) string`** (`site/pages.go`) builds the HTML that `SiteHandler` puts into `Meta.Body`:
  `<main style="..."><h1>meta.Headline</h1><p>meta.Description</p><ul>` and per article
  `<li><a href="PATH">Title</a><p>Description</p></li>`. All text is escaped. No articles: no `<ul>`. Empty description: no `<p>` in that item.
- **Links** are site-relative and lead to the language of the text shown (`ArticlePath(news.Language, slug)`), the article's canonical address:
  an untranslated article on `/ru` links to `/news/<slug>`. Its `<li>` then has `lang="uk"`; an item in the page language has no `lang`.
- **Lookup failure**, or no answer within one second (`feedLookupTimeout`): the page is still 200 with its meta and an empty root, as before this change; the service has logged the error.
- React replaces the content of the root on its first render, as on article pages.
- `SitePageService` gains `ListPublished(ctx, page, limit, category, lang) (*service.ListResult, error)`.
