# Photo upload fallback plan

Spec: `docs/superpowers/specs/2026-12-23-photo-upload-fallback-design.md`. Tests first (`test-author`), then the code, then
`reviewer`. No new dependencies. One additive migration (a new table). No commits without an explicit command.

## Task 1: backend

- `migrations/00027_media_files.sql`: `media_files(key TEXT PRIMARY KEY, content_type TEXT NOT NULL, data BYTEA NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now())`.
- `internal/models/media_file.go`: `type MediaFile struct { Key, ContentType string; Data []byte }`.
- `internal/repository/postgres/media_file.go`: `NewMediaFileRepo(pool)` with
  - `Save(ctx, file models.MediaFile) error`: a taken key is `errs.ErrConflict`;
  - `Get(ctx, key string) (*models.MediaFile, error)`: missing is `errs.ErrObjectNotFound`;
  - `Delete(ctx, key string) (bool, error)`: whether there was a file;
  - `ListStored(ctx, limit int) ([]string, error)`: keys outside `pending/`, oldest first;
  - `DeletePending(ctx, before time.Time) (int64, error)`: removes `pending/` files created before the time.
- `internal/storage/fallback`: `New(cloud service.MediaStorage, files Files, logger *slog.Logger, cloudBaseURL, serverBaseURL
  string) *Store`; `Files` is the repository contract above. `Store` implements `service.MediaStorage` (and so
  `service.ImageStorage`):
  - `Upload`: cloud first, at most 8 s. `ErrInvalidInput`, `ErrPayloadTooLarge`, `ErrConflict` and a cancelled caller are
    returned as is. Any other failure is logged as a warning, and the file goes to `files`; the result is
    `serverBaseURL + "/" + escaped key`. A key outside `pending/` gets `-<8 hex>` before its extension. After a failure
    the cloud is skipped for a minute (a success ends that).
  - `Inspect`, `Download`, `Copy`: from `files` when the key is there, else from the cloud. `Copy` of a kept file uploads it
    under the new key by `Upload`. `Download` keeps the size cap (`ErrPayloadTooLarge`).
  - `Delete`: from `files`; when it was not there, from the cloud (at most 8 s, an error at once while the cloud is skipped).
  - `PresignPut`: the cloud's.
  - `Open(ctx, key string) (*models.MediaFile, string, error)`: the kept file, or nil and the cloud's public URL. Keys outside
    `covers/`, `images/` and `ad-formats/`, or with `..`, are `errs.ErrObjectNotFound`.
  - `Sync(ctx) error`: removes pending files older than 24 h, then uploads every kept file to the cloud under its key and
    deletes it from `files` (`ErrConflict` from the cloud means it is there already). A rejected file (`ErrInvalidInput`) is
    logged and skipped; another failure ends the round with an error, keeping the file. `Run(ctx, interval)` repeats it.
- `internal/service`:
  - options `WithServerMedia(baseURL string) NewsOption` and `WithAdServerMedia(baseURL string) AdFormatOption`, passed last to
    `NewNewsService` / `NewAdFormatService`: URLs under it are storage URLs exactly like those under `publicBaseURL` (kept,
    copied, renamed, deleted, listed in the archive).
  - `NewsRepository.ListArchiveImages` takes `urlPrefixes []string`.
  - After an upload the object's key is taken from the returned URL, since the storage may change it; a failed save deletes
    that key.
  - `UploadImage(ctx, upload CoverUpload) (*PendingImage, error)`, `PendingImage{Key string; OnServer bool}`: checks the
    file as a cover is checked, stores it under a new `pending/images/` key; `OnServer` tells that its URL is under the server
    base. Without storage: `ErrServiceUnavailable`.
- `internal/transport/http`:
  - `POST /api/admin/news/image-uploads/file`, multipart field `file`, answers 201 `{"key": "...", "stored_on":
    "cloud"|"server"}`; the read and write deadlines are extended to 2 minutes, for slow connections.
  - `handler.NewMediaHandler(files)`: `GET|HEAD /media/*key`: the kept file with its content type and `Cache-Control: public,
    max-age=300`, a 302 to the cloud with `Cache-Control: no-cache`, 404 for a refused key, 503 on another failure.
- `cmd/main.go`: the wrapper replaces the R2 client when `SITE_BASE_URL` is set; `Run` joins the background jobs.
- Docs: `deploy/README.md`, `backend/README.md`.

## Task 2: frontend

- `src/api/news.ts`:
  - `uploadFile(uploadUrl, file, onProgress?, signal?, stallMs?)`: rejects with the network error and aborts when there is no
    progress for `stallMs`;
  - `uploadImageToServer(file, onProgress?, signal?): Promise<{ key: string; stored_on: 'cloud' | 'server' }>`: XHR POST of
    `FormData` field `file` with credentials to `/api/admin/news/image-uploads/file`; a failure rejects with the server's
    message, 401 dispatches `mandat:unauthorized`.
- `src/hooks/use-image-uploads.ts`: `ImageItem.warning: string | null`. The direct upload failed (not cancelled) →
  progress 0, `uploadImageToServer`; success makes the photo `ready` with a warning, a failure is the error as before.
  A failed `requestImageUpload` stays an error: the server itself refused.
- Warnings: `server`: «Хмарне сховище недоступне. Фото збережено на сервері сайту, у хмару воно перейде автоматично.»;
  `cloud`: «Напряму в хмару завантажити не вдалося, тому фото завантажено через сервер сайту.»
- `src/components/admin/NewsImagesField.tsx`: the warning under the thumbnail, `role="status"`, not red.
- `src/lib/server-media.ts`: `savedOnServer(before: AdminNews | null, after: AdminNews): boolean`: the saved article has a cover
  or photo under `/media/` that it did not have before. `src/pages/Admin.tsx` then shows after the save, `role="status"`:
  «Новину збережено. Хмарне сховище недоступне, тому нові фото поки зберігаються на сервері сайту.»

## Task 3: fixes after the review

- **Deletions are never lost.** Migration 00027 also creates `media_deletions(key TEXT PRIMARY KEY, created_at TIMESTAMPTZ
  NOT NULL DEFAULT now())`. `Files` and `MediaFileRepo` gain `QueueDeletion(ctx, key) error` (queued twice is fine),
  `DeletionQueued(ctx, key) (bool, error)`, `ListDeletions(ctx, limit int) ([]string, error)` (oldest first) and
  `FinishDeletion(ctx, key) error`.
  - `Store.Delete`: queues the key first (a failure is returned), then removes the kept file. When there was one, or the
    cloud is skipped, it returns nil and leaves the key queued. Otherwise it deletes from the cloud (8 s) and finishes the
    deletion; a cloud failure starts the skip, is logged as a warning, leaves the key queued and returns nil.
  - `Store.Upload`: a key queued for deletion is taken: `ErrConflict`, before the cloud is called.
  - `Store.Sync`: after `DeletePending`, carries out the queued deletions (kept file, cloud, then finish), then moves files.
    Moves and deletions run in one goroutine, so a file deleted while it is being moved goes in the next round.
- **One bad file does not stop a round.** In both steps a failure goes on to the next key; three in a row end the round. The
  failures are joined into the returned error. `Sync` ends the cloud skip on a successful move and never starts it.
- `keptKey` cuts the file name so that with the suffix it is at most `service.MaxFileNameLen` characters.
- `UploadImage` takes the type from the bytes, whatever the file name says (`photo.jfif`, no extension, JPEG named `.png`);
  its validation errors name the field `file`.
- The upload endpoint's read deadline is 10 minutes: ten large photos may share a slow link.
- `/media` answers carry an `ETag`; a matching `If-None-Match` gets 304.
