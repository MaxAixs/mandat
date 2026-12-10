# Article SEO, Tags and Photo Credits — Plan

Spec: `docs/superpowers/specs/2026-12-10-article-seo-tags-photo-credits-design.md`.
Tests are written first by `test-author` (four independent batches below), then the code.

## Contracts

### Backend models (`internal/models`)

```go
// News — new fields
MetaDescription string
Tags            []string // never nil after a read
ImageCaption    string   // cover
ImageAuthor     string   // cover
ImageCaptions   []string // aligned with ImageURLs
ImageAuthors    []string // aligned with ImageURLs

// TranslationText — new fields (authors are never translated)
MetaDescription string
Tags            []string
ImageCaption    string
ImageCaptions   []string
```

### Service (`internal/service`)

```go
const (
	MaxMetaDescriptionLen = 300 // runes
	MaxTags               = 10
	MaxTagLen             = 40  // runes
	MaxCaptionLen         = 300 // runes
	MaxAuthorLen          = 100 // runes
)

// ImageInput is one requested image with its optional caption and author.
type ImageInput struct{ URL, Caption, Author string }

// NewsInput — new/changed fields
MetaDescription string
Tags            []string
ImageCaption    string
ImageAuthor     string
Images          []ImageInput // nil keeps the current images, captions and authors
```

Validation (`validateNews`), all values trimmed first; error fields in brackets:
- meta description > 300 runes [`meta_description`];
- tags: empty ones dropped, duplicates dropped case-insensitively (first spelling kept);
  a tag with `#` or `,` or > 40 runes, or more than 10 tags [`tags`];
- cover caption > 300 [`image_caption`], cover author > 100 [`image_author`];
- an image caption > 300 or author > 100 [`images`].

`SaveTranslation` trims and normalizes the new text fields the same way and requires
`len(ImageCaptions) == len(article.ImageURLs)` [`image_captions`].

### Repository (`internal/repository/postgres`)

- Migration `00022_news_seo_tags_captions.sql` per the spec.
- `newsColumns`, insert, update, scan carry the new columns (nil slices stored as `{}`).
- Localized reads: `COALESCE(t.x, n.x)` for meta description, tags, cover caption; image
  captions take the translation only when its length equals the original's, else the original;
  authors always from `news`.
- `sourceHashSQL` also hashes meta description, tags, cover caption and image captions.
- `SearchPublished`: title ILIKE **or** a tag equal to the query ignoring case (localized tags).
- `TranslationRepo`: `ListTranslations`, `SaveTranslation`, `ClaimTranslations` (job source),
  `CompleteTranslation` carry the new translation fields.

### Translator (`pkg/translator`)

Input and strict output schema gain `meta_description` (string), `tags` (string array),
`image_caption` (string), `image_captions` (string array). Decoding fails (retryable) when a field
is missing, an array length differs from the source, or a non-empty source value (including an
array element) comes back empty.

### HTTP DTO

- `NewsRequest`: `meta_description`, `tags`, `image_caption`, `image_author`,
  `images: [{url, caption, author}]` (missing key keeps current images).
- `NewsResponse` (admin) and `PublicNewsDetailResponse`: `meta_description`, `tags` (always an
  array), `image_caption`, `image_author`, `images: [{url, caption, author}]` (always an array).
- `TranslationRequest` / `TranslationResponse`: `meta_description`, `tags`, `image_caption`,
  `image_captions`.

### Frontend

- `src/types`: `NewsImage {url, caption, author}`; `NewsFormValues` gains `meta_description`,
  `tags`, `image_caption`, `image_author`, `images: NewsImage[]`; `AdminNews.images: NewsImage[]`;
  `NewsTranslation` / `TranslationFormValues` gain `meta_description`, `tags`, `image_caption`,
  `image_captions`. `ArticleDetail` gains `metaDescription`, `tags`, `imageCaption`,
  `imageAuthor`; `images` becomes `ArticleImageItem[] {url, caption?, author?}`.
- `src/api/news.ts` `PublicNewsDetail` mirrors the backend; `getPublicNewsArticle` maps it.
- `src/lib/tags.ts`: `MAX_TAGS`, `MAX_TAG_LENGTH`, `addTags(tags, raw) => {tags, error}` (splits on
  commas, trims, drops empty and case-insensitive duplicates, rejects `#`, length and count).
- `src/hooks/use-document-meta.ts`: `useDocumentMeta(title?, description?)` sets
  `document.title = "<title> — МАНДАТ"` and `<meta name="description">`, restores both on unmount.
- `Article.tsx`: uses `useDocumentMeta(article.title, article.metaDescription || article.excerpt)`;
  cover and inline images render as `<figure>` + `<figcaption>` (caption, «Фото: author»);
  `ArticleTags` renders links to the localized `/search?q=<tag>`.
- i18n: `article.photoBy` («Фото:», «Фото:», «Photo:»), `article.tags` («Теги», «Теги», «Tags»).
- Editor: `#news-meta-description` with counter, `NewsTagsField` (`#news-tags`), cover
  `#news-image-caption` / `#news-image-author`, per-image caption/author inputs in
  `NewsImagesField`; `useImageUploads` items carry `caption`/`author`, `values` are `NewsImage[]`.
- `NewsTranslationPanel`: SEO description, tags, cover caption and image captions.

## Tasks

1. Tests (test-author, parallel): repository integration; service + translator unit; HTTP
   handler/DTO; frontend.
2. Backend: migration, models, repository, translator, service, DTO/handler.
3. Frontend: types/API, tags lib, document meta hook, article page, editor, translation panel.
4. Verify: gofmt, go vet, go test (integration in throwaway containers), npm lint/build/test.
5. Review (`reviewer`), fix findings, re-verify.
