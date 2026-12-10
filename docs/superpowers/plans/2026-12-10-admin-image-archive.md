# Admin Image Archive — Plan

An admin section «Архів зображень» shows the photos already stored in the cloud (R2) so an author
can look at them, copy a link, or pick one straight into the article being edited.

## Decisions (agreed with the user)

- Contents: article covers (`covers/`) and article photos (`images/`). No ad-format images,
  pending uploads or videos.
- Each card: the photo, cover/photo label, caption, photographer, the article it belongs to and
  its date. Search by article title, caption and photographer. Newest articles first, «Показати ще».
- Insertion: the archive section has «Копіювати посилання»; the article editor has «Вибрати з
  архіву» next to the cover and in the photo list, which opens the same archive as a picker.
- View only: nothing can be deleted from the archive.

## Backend

- The list comes from the database: R2 knows nothing about articles, captions or authors, and
  every stored photo is referenced by an article. Only URLs under the storage public base count,
  so external links of old articles are left out.
- `GET /api/admin/images?page=&limit=&q=` → `{ items, page, limit, has_more }`, item
  `{ url, kind: cover|image, caption, author, news_slug, news_title, news_created_at }`.
  Same auth as the news admin. `q` up to 100 characters; storage not configured → empty list.
- Repository `ListArchiveImages(ctx, urlPrefix, query, limit, offset)`: covers and unnested
  photos with their captions/authors; ILIKE on title, caption, author; order: article created_at
  desc, id, cover first, then photo order.
- Picking an archive photo **copies** it for the article: a storage URL under `covers/` or
  `images/` that is not the article's own is read through R2 (`Download`, 10 MB cap), converted
  like any photo and stored under the article's own key. Sharing one object between articles
  would let one article's cleanup delete another article's photo.
  - Cover: `cover_url` pointing at another stored cover/photo (today it was saved as-is, shared).
  - Photos: such a URL in `images` (today rejected as "only the article's own images").
  - Missing object → validation error on the field; R2 failure → 503.
- `imgconverter.ToWebP` passes an already-WebP 1280×800 image through unchanged, so a copy is not
  re-compressed.

## Frontend

- `listArchiveImages` API call, `useImageArchive` hook (debounced search, pages, load more).
- `ImageArchive` component: search, grid, preview dialog, «Копіювати посилання»; picker mode adds
  «Вибрати». Admin section «Архів зображень».
- Editor: «Вибрати з архіву» at the cover (sets `cover_url`, fills empty caption/author) and in the
  photo list (adds the photo with its caption and author).

## Tests (primary agent while `test-author` is rate-limited)

Backend: converter passthrough; service list (paging, query limit, no storage, prefix); cover and
photo copy from the archive (download key, new key, missing object); handler query/response;
repository integration (throwaway DB). Frontend: API URL, archive component (cards, search, copy,
load more, pick), admin section, editor picks for cover and photos.
