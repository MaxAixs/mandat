# Home Page Selection: Hero and Category Main News — Design

## Terms (agreed with the user)

- **«Головна подія»** (`hero`): the single most important article of the site, assigned by
  an admin, shown in the home-page hero.
- **«Головна новина категорії»** (`main_event`): one per category, shown first on its
  category page.
- **«На головній»** (`featured`) is removed completely: its role, the first big card on the
  home page, now belongs to the newest category main event.

## Home page

The «Новини» rubric is removed (see «Rubric removal» below); the menu item that pointed to
`/` is renamed «Головна».

- **Hero:** the published `hero` article. If there is none, the newest published main event
  of any category. If there is none either, the static hero.
- **«Головні новини» cards** (paginated, all categories): the article shown in the hero never
  appears. The first card is the newest published main event other than the hero article,
  rendered large. The remaining cards follow in publication order, newest first; other main
  events get no special place here.
- **«Останні новини» strip and ticker:** plain publication order, unchanged.

## Rubric removal

Migration `00019_remove_news_rubric.sql` (changes data, runs only with the user's
permission):
- the Finland article moves to «Міжнародні новини» (by slug);
- every other «Новини» article moves to «Регіональні новини»;
- moved articles lose `main_event`;
- `news_category_check` no longer accepts «Новини».

Down widens the constraint again but does not move articles back. The domain category, the
frontend union, the category lists, mocks and the admin filter drop «Новини»; the admin
list filter gets an explicit «Усі» option.

## Category pages

The category main event comes first (large card), then publication order. Unchanged
except that `featured` no longer takes part.

## Data

- Migration `00017_news_hero.sql` (already applied locally): `hero` column plus the
  one-published-hero index.
- New migration `00018_drop_news_featured.sql` drops `idx_news_single_published_featured`
  and the `featured` column. This is destructive (the flag is lost); it runs only with the
  user's permission. Down recreates the column (default false) and the index.

## Backend API

| endpoint | order |
|---|---|
| `GET /api/news` (no category) | newest first |
| `GET /api/news?category=X` | category main event first, then newest first |
| `GET /api/news/home?page&limit` | without the hero article; the newest other main event first, then newest first |
| `GET /api/news/hero` | `{ "item": <public card> \| null }`: the hero, else the newest main event |

- Repository:
  - `ListPublished` handles the plain and category orders;
  - new `ListHomeFeed(filter)` uses CTEs that pick the hero article (hero first, then the
    newest main event) and the lead card (the newest main event other than it);
  - new `GetHero` uses the same hero pick.
- `featured` is removed from the model, DTOs, service input, repository, flag lock and the
  multipart form.
- The static routes `/api/news/home`, `/api/news/hero` and the existing `/api/news/search`
  shadow articles whose slug is exactly `home`, `hero` or `search` (accepted).

## Frontend

- `getHomeNews`: hero from `/api/news/hero`; `latestNews` and ticker from `/api/news`
  (chronological). The unused `articles` part is dropped.
- «Головні новини» section: loads `/api/news/home` with pagination; the first card on
  page 1 is large when it is a main event.
- `featured` is removed from types, the editor toggle, the admin star and «Матеріалів на
  головній» counter, the cards (`NewsCard` uses `large` only) and the mocks.
- The editor keeps «Головна новина категорії» and «Головна подія».

## Testing

- Repository integration (DB permission):
  - home feed: excludes the hero article, the lead main event comes first, the rest
    newest first, pagination;
  - `GetHero`: assigned hero, fallback, none;
  - plain and category orders;
  - the `featured` column is gone.
- Service/handler: the new endpoints (shape, `null`, errors), `featured` absent from
  requests and responses.
- Frontend: `getHomeNews` hero and latest news; the home section uses the home endpoint
  and the large first card; the editor has no «На головній»; the admin list has no star.
