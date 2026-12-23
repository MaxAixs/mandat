# Article photo placement plan

Spec: `docs/superpowers/specs/2026-12-23-article-photo-placement-design.md`. Tests first (`test-author`), then the code, then
`reviewer`. No new dependencies, no migration. No commits without an explicit command.

## Task 1: backend

- `internal/image/imgconverter`: `FitWidth = 1280`, `FitHeight = 1600`;
  `func FitToWebP(data []byte) ([]byte, error)` and the `Converter` method: same formats, limits, errors and EXIF handling
  as `ToWebP`; the oriented image is scaled down to fit FitWidth×FitHeight, ratio kept, never upscaled, never cropped. A WebP
  that already fits and carries no metadata or animation (first chunk `VP8 ` or `VP8L`) is returned as is once it decodes.
- `internal/service`: `ImageProcessor` gains `FitToWebP(data []byte) ([]byte, error)`; article images use it, the cover keeps
  `ToWebP`.
- `internal/richtext`:
  - `SanitizeHTML` keeps `<figure data-photo="N"></figure>` for N in 1..99 as a block of its own (also when nested in a
    paragraph, which it splits), without other attributes or content; the first marker of a number wins; any other
    `<figure>` stays an ordinary block wrapper.
  - `func StripPhotos(html string) string` removes the markers.
  - `func PlacePhotos(text, original string) string` puts the markers of `original` into `text` (its own are removed first):
    after the same number of p/h2/h3 blocks, or `round(before*m/n)` when the block counts n and m differ.
- `internal/service`: `validateTranslation` and `translateOne` strip markers from translated text.
- `internal/repository/postgres`: `ClaimTranslations` returns a source without markers; `sourceHashSQL` ignores them (hashes of
  texts without markers stay identical); public reads of a translated article apply `PlacePhotos`.
- `internal/transport/http/site/meta.go`: the server-rendered body has no markers.

## Task 2: frontend

- `src/lib/rich-text.ts`: `sanitizeEditorHtml` mirrors the backend marker rules;
  `renumberPhotos(html: string, next: (photo: number) => number | null): string` rewrites or drops (null) markers.
- `src/lib/media-placement.ts`: `placeMedia` puts a marked image at its marker; unmarked ones are spread over the lines as
  before, counting only unmarked images; markers without an image and repeated markers are ignored. At one gap: marked
  images in text order, then the video, then unmarked images.
- `src/components/admin/RichTextEditor.tsx`: optional prop `photos?: { preview: string; caption: string }[]`; without it there
  is no «Фото» button.
- `src/components/admin/NewsEditorDialog.tsx`: passes the photos, renumbers markers on move and remove, and on save leaves out
  markers of photos that failed to upload.
- `src/components/ArticleImage.tsx`: the whole photo, centered, at most `min(80vh, 720px)` high; the caption is as wide as the
  photo.
