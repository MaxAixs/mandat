# Image file names (editor sets the stored name)

**Goal:** the author names the stored file of the cover and of each article photo; the object is
saved as `covers/<name>.<ext>` / `images/<name>.<ext>`.

**Decisions (user, 2026-12-10):** cover and photos; the name is kept as typed (Cyrillic, spaces);
a taken name gets `-2`, `-3`…; renaming a saved photo moves the file (old object deleted, its old
address stops working).

## Rules
- Name: trimmed; a trailing image extension (`.jpg`, `.jpeg`, `.png`, `.webp`, `.gif`, any case) is
  dropped; empty means the automatic name `<slug>-<8 hex>`; at most 100 characters; no `/ \ ? # % " < > | *`,
  no control characters, no `..`, may not start with `.`. Field errors: `cover_file_name`, `images`.
- Extension comes from the stored content (`webp` after conversion).
- Never overwrite: R2 `PutObject` is sent with `If-None-Match: *`; an existing key is `errs.ErrConflict`
  from storage, and the service tries `<name>-2` … `<name>-100`; past that a validation error on the field.
  Every upload key is random today, so the conditional put changes nothing for them.
- Public URLs escape the key per path segment (`url.PathEscape`); the service unescapes a stored URL
  back into its key (ownership, deletion, archive copy). ASCII keys keep identical URLs.
- A named photo is always uploaded from bytes (pending upload downloaded even without a processor),
  never `Copy`-ed, so the conditional put guards it.
- Rename: a kept stored photo (or the article's own stored cover) whose requested name differs from the
  name in its key is downloaded and uploaded under the new name; the old object is released after the save
  as a dropped photo / replaced cover. Same name → untouched. An external cover link keeps ignoring the name.

## API
- JSON `cover_file_name`, `images[].file_name`; multipart `cover_file_name`. Responses unchanged: the name is
  the last segment of the URL.

## Frontend
- «Назва файлу» under the cover link and per photo (with caption/author); prefilled from the stored URL
  (decoded, without extension); hint with the resulting key and the `-2` rule; client-side check of the same rules.
