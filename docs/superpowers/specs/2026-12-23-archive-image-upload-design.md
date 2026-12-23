# Adding images to the image archive

Date: 2026-12-23. Requested by the user: a button in the image archive that uploads images to the cloud storage.
The design of 2026-12-10 made the archive read-only; this adds uploads to it. Deleting stays out of scope.

## Decisions

- **A table for photos without an article:** `archive_images (id, url UNIQUE, caption, author, created_at)`, migration 00028. The archive list
  is the photos of articles plus this table, newest first. The search covers the caption and the author.
- **One request through our server:** `POST /api/admin/images` (same session as the archive), multipart `file`, `caption`, `author`.
  The server converts the photo like an article photo (WebP, whole, up to 1280×1600) and stores it in R2 as `archive/<32 hex>.webp`.
  While R2 is unavailable the server keeps the photo and moves it later, as with every other photo.
- **Response 201:** the archive item and where it went: `{ "url", "kind": "upload", "caption", "author", "news_slug": "", "news_title": "",
  "news_created_at": <upload time>, "stored_on": "cloud" | "server" }`.
- **Limits** as elsewhere: jpg, png, webp or gif told by the bytes, 10 MB (413), caption 300 and author 100 characters, both optional and
  trimmed. No file or a wrong type is 400; without storage 503.
- **Using it:** `archive/` photos can be picked for a cover or an article photo; the article gets its own copy, so saving or deleting an
  article never touches the archive photo.
- If the row cannot be saved, the stored file is deleted again.

## Backend names

- `models.ArchiveKindUpload = "upload"` (exists), `ArchiveImage.NewsCreatedAt` is the upload time for it.
- `NewsRepository.AddArchiveImage(ctx, image *models.ArchiveImage) error`: saves url, caption, author and sets `NewsCreatedAt`.
  `testsupport.StubRepo` has it already, with `ArchiveUploads` and `AddArchiveErr`.
- `service.ArchiveUpload{ File CoverUpload; Caption, Author string }`, `service.AddedArchiveImage{ Image *models.ArchiveImage; OnServer bool }`,
  `(*NewsService).AddArchiveImage(ctx, upload ArchiveUpload) (*AddedArchiveImage, error)`; the handler's `NewsService` interface has it too.
- `fallback.Store.Open` serves `archive/` keys.

## Frontend

- `src/types`: `ArchiveImage.kind` gets `'upload'`; `AddedArchiveImage` is `ArchiveImage` with `stored_on: 'cloud' | 'server'`.
- `src/api/news.ts`: `addArchiveImage(file: File, credits: { caption: string; author: string }, onProgress?, signal?): Promise<AddedArchiveImage>`
  (XHR, form fields `file`, `caption`, `author`, `withCredentials`; errors as in `uploadImageToServer`).
- `ImageArchive` (the admin section and the picker) gets the button «Додати зображення», which opens a hidden file input
  (`aria-label="Файли зображень"`, `multiple`, the accepted types). The chosen files are listed in `<ul aria-label="Нові зображення">`: thumbnail, name, inputs
  `aria-label="Підпис: NAME"` and `aria-label="Автор: NAME"`, the button `aria-label="Прибрати: NAME"`. A file with a wrong type or size shows its
  error (`validateImageFile`) and is never sent. Choosing more files adds to the list.
- «Завантажити в архів» sends the valid files one after another, with progress. A stored one leaves the list; a failed one stays with its error and can
  be sent again. «Скасувати» empties the list and stops a running upload.
- After at least one success the search is cleared, the archive reloads from page 1 and `role="status"` says «Додано зображень: N». If a photo was
  kept on the server: «Хмарне сховище недоступне. Фото збережено на сервері сайту, у хмару воно перейде автоматично.»
- An uploaded photo is labelled «Завантажено» with its date and no article title. Preview, copy and pick work as for the others; without a caption
  its accessible name is «Зображення з архіву».
