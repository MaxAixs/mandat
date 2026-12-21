# Article Browser Tab Title — Plan

**Spec:** `docs/superpowers/specs/2026-12-20-article-tab-title-design.md`

**Goal:** an optional per-language `tab_title` for articles, editable in the admin panel, overriding
the browser tab title and server-rendered `<title>`; empty falls back to `«<title> — МАНДАТ»`.

**Tech Stack:** Go, Gin, pgx, goose, openai-go · React 19, TypeScript, node:test.

## Global Constraints

- Layering as today: services own interfaces; handlers never call DB/OpenAI directly; logging
  only in services; every service/repo function starts with `const fc = "..."` and wraps with `%w`.
- Primary agent never edits `*_test.go`, `*.test.ts(x)` or `testdata/`: tests are written by
  `test-author` before implementation (RED step). No commits without the user's command.
- Applying additive migration `00025` via backend startup is fine; integration tests that write
  to the database still require the user's permission for the target database.
- Frontend has unrelated uncommitted changes: do not revert or reformat them.

## Review Focus

- Empty `tab_title` in the original and in a translation falls back to `«<title> — МАНДАТ»` in
  that language, never to another language's title.
- A non-empty `tab_title` is shown exactly as typed (trimmed), without ` — МАНДАТ`.
- Changing `tab_title` on the original queues automatic translations again but leaves manual
  translations untouched.
- `og:title` stays the article headline while `<title>` uses `tab_title`.
- Migration is additive and existing articles get `''`; no data is rewritten.

## Contracts

### Backend models (`internal/models`)

```go
// News — new field (after Title)
TabTitle string // optional browser-tab title; empty falls back to the article title

// TranslationText — new field (after Title)
TabTitle string
```

### Service (`internal/service`)

- `const MaxTabTitleLen = 120`.
- `NewsInput` gains `TabTitle string`.
- `validateNews`: `strings.TrimSpace(input.TabTitle)`; > 120 runes →
  `errs.NewValidationError("tab_title", "tab title must be at most 120 characters")`.
- `validateTranslation`: same trim and limit, field `tab_title`.
- `buildNews` copies `TabTitle`; `SaveTranslation` stores it through `TranslationText`.

### Repository (`internal/repository/postgres`)

- Migration `00025_news_tab_title.sql`: add `tab_title TEXT NOT NULL DEFAULT ''` and checks
  `char_length(tab_title) <= 120` to `news` and `news_translations`; Down drops both.
- `newsColumns` and localized columns carry `tab_title`; localized value is
  `COALESCE(t.tab_title, n.tab_title)`; `scanNews` scans `news.TabTitle`.
- `insertNews` and `updateNews` persist `news.TabTitle`; `sourceHashSQL` includes `n.tab_title`.
- `TranslationRepo`: `ListTranslations` selects/scans `tab_title`; `SaveTranslation` inserts/updates
  it; `ClaimTranslations` returning/scans `n.tab_title` into `job.Source.TabTitle`;
  `CompleteTranslation` stores `text.TabTitle`.

### Translator (`pkg/translator`)

`translationJSON`, strict `resultSchema`, instructions, `Translate` input and `decodeResult` gain
`tab_title` (required string, trimmed, empty source must stay empty).

### HTTP DTO/handlers

- `NewsRequest.TabTitle json:"tab_title"` → `NewsInput`; multipart `formField(form, "tab_title")`.
- `TranslationRequest.TabTitle` → `ToText`.
- `NewsResponse`, `PublicNewsDetailResponse`, `TranslationResponse` gain `tab_title`.
- Maps in `NewsToResponse`, `NewsToPublicDetailResponse`, `TranslationsToResponse`.

### Site meta (`internal/transport/http/site/meta.go`)

`ArticleMeta`: `Title` is trimmed `news.TabTitle` when non-empty, else
`news.Title + titleSeparator + SiteName`; `Headline` remains `news.Title`.

### Frontend

- `types/index.ts`: `NewsFormValues.tab_title?: string`; `NewsTranslation.tab_title: string`;
  `TranslationFormValues.tab_title: string`; `ArticleDetail.tabTitle?: string`.
- `api/news.ts`: `PublicNewsDetail.tab_title?: string`; `getPublicNewsArticle` copies non-empty
  `tab_title` to `article.tabTitle`.
- `lib/news-validation.ts`: `MAX_TAB_TITLE_LENGTH = 120`; error on longer trimmed value.
- `NewsEditorDialog.tsx`: input `#news-tab-title`, label «ЗАГОЛОВОК ВКЛАДКИ» under «ЗАГОЛОВОК»,
  prefilled from `article.tab_title`, saved in form values, empty by default.
- `NewsTranslationPanel.tsx`: input `[id$="tab-title"]`, label «ЗАГОЛОВОК ВКЛАДКИ», prefilled and
  saved with translation values.
- `use-document-meta.ts`: `useDocumentMeta(title?, description?, tabTitle?)` — trimmed non-empty
  `tabTitle` replaces `document.title`; otherwise unchanged `«title — МАНДАТ»`.
- `Article.tsx`: passes `article.tabTitle` as third argument.

## Tasks

1. [ ] **test-author (RED):** backend tests — service validation/create/update/translation;
   repository integration (insert/update/scan, localized fallback, source hash requeue,
   translation list/save/claim/complete); translator fixture; site meta; HTTP admin JSON,
   multipart, translation endpoint, public detail; frontend document-meta fallback/custom and
   admin editor/translation panel fields and validation.
2. [ ] **Backend implementation:** migration, models, repository, translator, service, DTO,
   handlers, site meta.
3. [ ] **Frontend implementation:** types, API mapping, validation, editor, translation panel,
   document meta hook, Article page.
4. [ ] **Verify:** `gofmt`, `go vet`, `go test ./...` (non-destructive tests; integration only on
   permission), `npm run lint`, `npm run build`, `npm test`. Apply migration to local dev DB by
   restarting backend container.
5. [ ] **Review:** dispatch `reviewer`, fix findings, re-verify.
