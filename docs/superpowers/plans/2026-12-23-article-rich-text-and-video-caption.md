# Article Rich Text Toolbar and Video Caption Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` (recommended) or `superpowers:executing-plans` to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Tests are written by the `test-author` subagent (Claude Sonnet) before production code; the primary session implements and integrates.

**Goal:** Let editors format article bodies with a shared rich-text toolbar and attach an optional localized caption to the article video, while safely preserving and rendering legacy plain-text content.

**Architecture:** Store sanitized HTML in the existing `text` field with a `text_format` marker (`plain` default, `html` after a rich save). A backend `richtext` package owns allowlisting, legacy conversion and visible-text checks; the repository normalizes read rows while leaving stored legacy data and source hashes intact. A toolbar-driven `contenteditable` React component emits HTML for both the article and translation editors. Video captions live in `video_caption` columns, are localized like other translated fields, and render below the public video.

**Tech Stack:** Go 1.27, Gin, pgx, goose, `golang.org/x/net/html`, OpenAI Responses API · React 19, TypeScript, Tailwind, node:test + jsdom.

**Spec:** `docs/superpowers/specs/2026-12-23-article-rich-text-design.md`

## Global Constraints

- No new frontend or backend third-party packages. Use the existing `golang.org/x/net/html`; `go mod tidy` may move `golang.org/x/net` from indirect to direct.
- Migrations are additive only: `00026` adds `text_format` and `video_caption` to `news` and `news_translations`; never rewrite or delete stored rows.
- `text` remains the API/storage field. All API reads return normalized HTML; save paths accept HTML and sanitize it server-side. Legacy `plain` rows are converted only on read.
- `sourceHashSQL` keeps the stored `n.text` representation unchanged (never hash normalized HTML). Existing hashes for articles with empty `video_caption` must stay identical; append the caption only when non-empty.
- The article title remains the page's only `h1`; toolbar headings are `h2`/`h3`.
- Caption limit is 300 characters everywhere. Caption is plain text; removing or having no video clears captions on the article and every translation.
- Do not commit or push without an explicit user command — this overrides any commit step from skill templates. Leave unrelated uncommitted SEO changes untouched (`frontend/src/App.tsx`, `frontend/tests/public-routing.test.tsx`, `frontend/src/pages/NotFound.tsx`, `backend/internal/service/news_sitemap_test.go`, `docs/superpowers/plans/2026-12-22-seo-audit-fixes.md`).
- Database safety: repository integration tests write/truncate test data. Add them now, but run them only after the user explicitly approves the target test database; default `go test ./...` without `DATABASE_URL` must stay non-destructive.
- Per `AGENTS.md`, dispatch `test-author` for RED tests before each task's production code; use the primary session only if `test-author` cannot run.

## Review Focus

1. **Unsafe or malformed links/markup**: `javascript:`, `data:`, protocol-relative `//host`, backslashes, control characters and malformed URLs must never survive as `href`/attributes; link text remains, scripts/styles and their contents disappear, and external `http(s)` links get `target="_blank" rel="noopener noreferrer"`.
2. **Legacy plain text with markup-like characters/newlines**: text containing `<script>`, `&`, blank lines and single newlines must display as literal escaped text with preserved breaks, and a done translation must not become stale merely because reads now normalize plain text.
3. **Whitespace-only/empty published markup**: `<p></p>`, `<p><br></p>`, whitespace and `&nbsp;` do not satisfy published/scheduled text validation; drafts still save empty, and translations/read responses do not return broken text.
4. **Caption lifecycle across languages**: removing a video clears captions on the article and every translation; saving a translation for an article without video stores empty caption; an AI caption is stripped of markup, trimmed and capped at 300.
5. **Toolbar selection edge cases**: a selected existing `<q>«…»</q>` is not double-wrapped, empty link URL removes a link at the caret/selection, Escape cancels the link form, invalid URLs do not create links, and pasted rich HTML inserts plain text only.

## Amendments (2026-12-23, before Task 2)

1. **Server-rendered body (new, Task 4b).** Commit `3c72714` writes the article text into the page HTML
   (`backend/internal/transport/http/site/meta.go`, `articleBody`), splitting `news.Text` into lines and escaping it.
   With HTML in `text` crawlers would see literal tags. `articleBody` writes `<h1>` (escaped title) followed by
   `richtext.SanitizeHTML(news.Text)`; `indexing_test.go` changes accordingly. The spec
   includes this since 2026-12-23.
2. **`TextFormat` after a read.** Repository reads always return HTML in `news.Text`, so they set
   `news.TextFormat = TextFormatHTML`; the stored marker only selects the conversion. Writing a read article back is safe.
3. **`SanitizeHTML` without tags** decodes entities before the plain-text conversion, so `a &amp; b` is not escaped twice.
4. **Editor commands** go through `document.execCommand` (IME and caret formatting keep working). Undo has its own
   snapshot history (`frontend/src/lib/editor-history.ts`): native undo corrupted the text after a quote was removed. The emitted
   value is always the output of `sanitizeEditorHtml`. Bold is disabled inside headings and italic inside a quote:
   both already look that way.
5. **Quote is a toggle**: pressed inside an existing quote it removes the quote and its guillemets. Outer straight or
   curly quotes of the selection are replaced by `«…»`.
6. **Escape in the link form** must not close the surrounding Radix dialog (`onEscapeKeyDown` on `DialogContent`);
   Enter in the URL field applies the link and never submits the article form.
7. **Media placement** counts the `<br>` lines of a `<p>` as places too, because legacy articles have one newline per
   paragraph; media never stands between a subheading and its text.
8. **Untouched legacy text stays plain.** `Update` keeps the stored plain text when the submitted HTML equals its
   conversion, so changing only a flag does not queue the translations again.

---

### Task 1: Backend rich-text core and format model

**Files:**
- Create: `backend/internal/richtext/richtext.go`, `backend/internal/richtext/richtext_test.go`
- Modify: `backend/internal/models/news.go`
- Modify: `backend/go.mod` (only via `go mod tidy` if needed)

**Interfaces:**
- Add to `models/news.go`:
  - `type TextFormat string`
  - `const TextFormatPlain TextFormat = "plain"`, `TextFormatHTML TextFormat = "html"`
  - `func (f TextFormat) Valid() bool`
- Export from `richtext`:
  - `PlainToHTML(raw string) string`
  - `SanitizeHTML(raw string) string`
  - `Normalize(raw string, format models.TextFormat) string`
  - `VisibleText(rawHTML string) string`

- [ ] **Step 1: Dispatch `test-author` for failing `richtext_test.go`.** Cover:
  - allowlist `p`, `br`, `strong`, `em`, `q`, `a[href]`, `h2`, `h3`; strip classes/styles/event attributes/unknown attributes;
  - drop `script`/`style` contents, unwrap harmless unknown tags keeping text;
  - URL cases from Review Focus 1: `http://`, `https://`, `mailto:`, single-slash `/...`, bare domain; reject `javascript:`, `data:`, `//host`, malformed URLs and backslash tricks; keep link text; external attrs exactly;
  - top-level inline runs wrapped into `<p>`; translator output that dropped all markup still becomes safe paragraphs with line breaks;
  - `PlainToHTML`: escape `<`, `>`, `&`, quotes as needed; blank lines separate `<p>` blocks, single newlines become `<br>`, outer blank lines trimmed, empty stays empty;
  - `Normalize` selects plain conversion vs HTML sanitization;
  - `VisibleText`: ignores tags/entities/NBSP/whitespace and returns empty for `<p></p>`, `<p><br></p>`, `<p>&nbsp;</p>`.
- [ ] **Step 2: Run RED** — `go test ./internal/richtext ./internal/models`; expect missing package/functions.
- [ ] **Step 3: Implement** `TextFormat` and `richtext` with `golang.org/x/net/html`. Keep functions pure, no logging, and deterministic serialization. Run `go mod tidy` if `golang.org/x/net` moves to a direct requirement.
- [ ] **Step 4: Verify GREEN** — `go test ./internal/richtext ./internal/models`.

---

### Task 2: Migration, models, repository persistence and normalized reads

**Files:**
- Create: `backend/migrations/00026_news_rich_text_video_caption.sql`
- Modify: `backend/internal/models/news.go`, `backend/internal/models/translation.go`
- Modify: `backend/internal/repository/postgres/news.go`, `backend/internal/repository/postgres/translations.go`
- Modify: `backend/internal/repository/postgres/news_integration_test.go`, `translations_integration_test.go`

**Interfaces:**
- Migration adds to both `news` and `news_translations`:
  - `text_format TEXT NOT NULL DEFAULT 'plain'` with check in `('plain','html')`;
  - `video_caption TEXT NOT NULL DEFAULT ''` with `char_length(video_caption) <= 300`.
  - Down drops constraints then columns; nothing existing is rewritten.
- Models:
  - `models.News.TextFormat TextFormat` (after `Text`), `models.News.VideoCaption string` (after `Video`);
  - `models.TranslationText.VideoCaption string`;
  - `models.Video` stays `{Kind, URL}`.
- Repository behavior:
  - `newsColumns`/`localizedColumns` include `text_format` and `video_caption`; localized text format and caption use `COALESCE(t..., n...)`;
  - scans read the stored format and set `news.Text = richtext.Normalize(news.Text, format)` and `news.VideoCaption = caption`;
  - insert/update persist `news.TextFormat` and `news.VideoCaption`;
  - translation list scans `text_format` + `video_caption`, normalizes text for return and fills `TranslationText.VideoCaption`;
  - `SaveTranslation` and `CompleteTranslation` write `text_format = 'html'` and `video_caption`;
  - `ClaimTranslations` reads `n.text_format` + `n.video_caption`, normalizes `job.Source.Text` using the stored format and fills `job.Source.VideoCaption`, while the SQL-computed hash still uses raw stored columns;
  - `sourceHashSQL` keeps its current expression for `n.text` and appends `CASE WHEN n.video_caption <> '' THEN chr(31) || n.video_caption ELSE '' END`;
  - `syncTranslations` clears `video_caption` on all translation rows whenever `n.video_kind IS NULL`.

- [ ] **Step 1: Dispatch `test-author` for failing integration tests** (run only with permission):
  - additive round-trip of `text_format='html'`, normalized legacy `plain` read, and `video_caption` for article + translation;
  - localized fallback uses original text/format and caption when no done translation;
  - legacy plain row with `<script>`-like text is returned escaped as paragraphs while an existing done translation remains done (hash unchanged);
  - caption stored, translation listed/claimed/completed, and capture removal clears caption on every translation;
  - video kind/URL and caption consistency remains valid after migration.
- [ ] **Step 2: Implement models, migration and repository SQL/scanning.**
- [ ] **Step 3: Verify compile and non-DB tests** — `go test ./internal/repository/postgres` (integration skips without `DATABASE_URL`); `go test ./internal/models ./internal/richtext`; ask permission before running integration tests against a test database.

---

### Task 3: Service rules, caption lifecycle, and AI translation

**Files:**
- Modify: `backend/internal/service/news.go`, `news_validation.go`, `translation.go`
- Modify: `backend/pkg/translator/openai.go`
- Modify: `backend/internal/service/news_test.go`, `translation_test.go`
- Modify: `backend/pkg/translator/openai_test.go`

**Interfaces:**
- `NewsInput.VideoCaption string` (JSON mapping added in Task 4).
- `validateNews` sanitizes `input.Text` with `richtext.SanitizeHTML`, trims/validates `VideoCaption` via trim + `VisibleText` (no HTML in caption), max 300; published/scheduled text uses `VisibleText(input.Text) != ""`.
- `validateTranslation(text *models.TranslationText, imageCount int, hasVideo bool)` sanitizes `Text` and trims/validates `VideoCaption`; when `!hasVideo` it forces `VideoCaption = ""`.
- `Create`/`Update`: after `prepareVideo`, if the resulting video is nil clear `input.VideoCaption`; `buildNews`/`buildUpdated` write `TextFormatHTML` and `VideoCaption`; removing video therefore saves empty original caption.
- `SaveTranslation`: pass `news.Video != nil` to validation and save sanitized HTML/caption.
- `TranslationService.translateOne`: after a successful translator response, set `text.Text = richtext.SanitizeHTML(text.Text)` and `text.VideoCaption = capCaption(richtext.VisibleText(text.VideoCaption))` before queue completion (`capCaption` truncates to `MaxCaptionLen` runes).
- `pkg/translator` JSON/schema/instructions include `video_caption`; instructions explicitly preserve allowed article HTML tags/attributes and translate only text; decode requires the field and keeps empty source captions empty.

- [ ] **Step 1: Dispatch `test-author` for failing service/translator tests.**
  - service create/update sanitizes rich HTML, strips scripts, rejects empty visible published markup but allows empty draft; rich headings/links/quotes persist;
  - video caption trimmed, >300 rejected, cleared when submitted without video; update removing video clears caption; translation save clears caption when article has no video and preserves/validates it when video exists;
  - worker passes `VideoCaption` to translator, sanitizes returned HTML and caption, caps caption at 300, and still handles stale completion/retry paths;
  - translator request fixture includes `video_caption` and markup-preserving instructions; output missing `video_caption` fails decode; empty source caption remains empty.
- [ ] **Step 2: Run RED** — affected `go test ./internal/service ./pkg/translator` tests fail on missing fields/behavior.
- [ ] **Step 3: Implement service and translator changes**, keeping `fc`/`%w` conventions and no handler/repo access from services.
- [ ] **Step 4: Verify GREEN** — `go test ./internal/service ./pkg/translator`.

---

### Task 4: HTTP DTOs and admin/public API fields

**Files:**
- Modify: `backend/internal/transport/http/dto/request.go`, `response.go`, `media.go`
- Modify: `backend/internal/transport/http/handler/news.go`
- Modify: `backend/internal/transport/http/handler/news_test.go`, `public_news_test.go`

**Interfaces:**
- Requests: `NewsRequest.VideoCaption json:"video_caption"` → `NewsInput.VideoCaption`; multipart reads `video_caption`; `TranslationRequest.VideoCaption json:"video_caption"` → `TranslationText.VideoCaption`.
- Responses:
  - `VideoResponse` gains `Caption string json:"caption"`;
  - `VideoToResponse(video *models.Video, caption string) *VideoResponse`;
  - `NewsResponse.VideoCaption string json:"video_caption"` plus its `Video` object uses the same caption;
  - `TranslationResponse.VideoCaption string json:"video_caption"`;
  - `PublicNewsDetailResponse.Video` carries localized `Caption`; null video stays null; public list/feed shapes unchanged.
- DTO mapping uses `news.VideoCaption` consistently and translation mapping uses `translation.VideoCaption`.

- [ ] **Step 1: Dispatch `test-author` for failing handler/DTO tests.**
  - JSON and multipart create/update accept `video_caption` and pass it to the service; admin response returns `video_caption` and `video.caption`;
  - translation PUT accepts and returns `video_caption`;
  - public detail returns `video.caption` for uploaded and embed videos and `video: null` when absent; list responses still omit video;
  - sanitized HTML `text` is returned in admin and public detail responses (service fake supplies HTML).
- [ ] **Step 2: Run RED**, then implement DTO/handler changes.
- [ ] **Step 3: Verify GREEN** — `go test ./internal/transport/http/...`.

---

### Task 4b: Server-rendered article body

**Files:** `backend/internal/transport/http/site/meta.go`, `indexing_test.go`

- [ ] **Step 1: Tests** — headings, bold, links and quotes of `news.Text` appear as markup inside `<article>`; the title is
  escaped; script/style and event attributes never reach the page; empty text renders only the `<h1>`.
- [ ] **Step 2: Implement** amendment 1 and verify `go test ./internal/transport/http/...`.

---

### Task 5: Frontend shared rich-text editor in article and translation forms

**Files:**
- Create: `frontend/src/lib/rich-text.ts`, `frontend/tests/rich-text.test.ts`
- Create: `frontend/src/components/admin/RichTextEditor.tsx`, `frontend/tests/admin-rich-text-editor.test.tsx`
- Modify: `frontend/src/components/admin/NewsEditorDialog.tsx`, `NewsTranslationPanel.tsx`
- Modify: `frontend/src/lib/news-validation.ts`, `frontend/tests/news-video-validation.test.ts` (or rich-text validation suite)
- Modify: `frontend/src/index.css` (shared `.article-body` typography, including quote spacing)

**Interfaces:**
- `frontend/src/lib/rich-text.ts`:
  - `htmlToText(html: string): string`
  - `hasVisibleText(html: string): boolean` (handles tags, `&nbsp;`, entities and whitespace)
  - `normalizeLinkUrl(raw: string): string | null` (empty is handled by caller; accepts `http/https`, `mailto:`, single-slash root-relative; prepends `https://` to bare domains; rejects others)
  - `sanitizeEditorHtml(html: string): string` (browser/jsdom DOM allowlist mirror; server remains authoritative)
- `RichTextEditor` props:
  ```ts
  interface RichTextEditorProps {
    id: string
    labelledBy: string
    value: string
    onChange: (html: string) => void
    placeholder?: string
    invalid?: boolean
  }
  ```
- Toolbar controls with exact accessible names/labels: `Жирний`, `Курсив`, `Посилання`, `Заголовок 2`, `Заголовок 3`, `Цитата`, `Тире`; `role="toolbar"`, `aria-pressed` for bold/italic/H2/H3/active link, and inline link form (`Посилання` URL input, `Застосувати`, `Скасувати`); Escape closes/cancels.
- Toolbar behaviour: bold/italic toggle selected text or format the next typed text at a caret; link with no selection inserts the normalized URL as the link text; H2/H3 toggles back to paragraph when active; quote wraps selection as `<q>«…»</q>` or inserts `<q>«»</q>` with the caret between guillemets; em dash replaces selection with `—`; pasting inserts plain text only.
- `NewsEditorDialog` replaces `#news-text` textarea with `RichTextEditor` bound to `values.text`; label gets an id and validation uses `hasVisibleText` for published/scheduled; SEO keyword text uses `htmlToText(values.text)`. `NewsTranslationPanel` uses the same component for translated text with its own translated label id.

- [ ] **Step 1: Dispatch `test-author` for failing pure and jsdom interaction tests.**
  - pure tests: link normalization table from Review Focus 1/spec; `hasVisibleText` empty markup/NBSP cases; `htmlToText` entities/tags; editor sanitizer strips attributes/tags and sets external link attrs.
  - jsdom tests with real React `createRoot`: toolbar exists with accessible labels in both dialogs; bold/italic toggles and active state; H2/H3 toggles active block back to paragraph; quote wraps selection as `<q>«text»</q>`, inserts `<q>«»</q>` with caret inside without selection, and does not double-wrap existing quote; em dash inserts `—` replacing selection; link form creates/edits/removes links, invalid URL rejected, Escape cancels; paste inserts plain text; emitted HTML is allowlisted; published validation rejects empty markup and accepts visible markup; translation panel renders same toolbar and saves HTML/text.
  - adjust existing editor/translation tests that assumed a plain textarea for `text` (keep plain arrival converted to HTML in fixtures).
- [ ] **Step 2: Implement pure helpers, editor component, CSS typography, and form integrations.**
- [ ] **Step 3: Verify** — `npm test`, `npm run lint`, `npm run build` in `frontend/`.

---

### Task 6: Frontend video captions and public rich-text/media rendering

**Files:**
- Modify: `frontend/src/types/index.ts`, `frontend/src/api/news.ts` (if public/admin type plumbing needed), `frontend/src/api/index.ts` (only if mapping omits caption)
- Modify: `frontend/src/components/admin/NewsVideoField.tsx`, `NewsEditorDialog.tsx`, `NewsTranslationPanel.tsx`
- Modify: `frontend/src/lib/news-validation.ts`
- Modify: `frontend/src/components/ArticleVideo.tsx`, `frontend/src/pages/Article.tsx`
- Modify/create frontend public helpers: `frontend/src/lib/media-placement.ts` (HTML blocks; optionally `ArticleBody.tsx` if extracted)
- Modify tests: `frontend/tests/media-placement.test.ts`, `article-video.test.tsx`, `article-page.test.tsx`, `admin-news-video.test.tsx`, `admin-translation-panel.test.tsx`, `admin-news-editor.test.tsx`, `news-video-validation.test.ts`, and other article fixtures that feed plain text to `ArticleContent`

**Interfaces:**
- Types:
  - `NewsFormValues.video_caption?: string`; `AdminNews` inherits;
  - `NewsTranslation.video_caption: string`; `TranslationFormValues.video_caption: string`;
  - `NewsVideo.caption?: string` (public API supplies localized caption when non-empty/empty string); `ArticleDetail.video` unchanged type.
- `NewsVideoField` props add `videoCaption: string`, `onCaptionChange: (value: string) => void`, `captionError?: string`. Show `ПІДПИС ДО ВІДЕО` input (`id="news-video-caption"`, max 300) only while a video file key/URL is present (pending upload, current file, or link); hide after removal.
- `NewsEditorDialog`: initialize `video_caption` from `article.video_caption ?? ''`; `removeVideo` clears `video_caption` and its error; submit sends empty caption when no video.
- `NewsTranslationPanel`: include `video_caption` in form values; show caption input only when `article.video` exists; saving without video keeps empty.
- `validateNewsPayload`: caption max 300 only when a video is present; new error key `video_caption`.
- `ArticleVideo`: render a `<figure>` containing the player (file `<video>` or embed 16:9 iframe) and, when `video.caption` is non-empty, `PhotoCaption` below the player using its muted caption style. Works for both kinds.
- Media placement:
  ```ts
  export function splitTopLevelBlocks(html: string): string[]
  export type MediaSegment =
    | { type: 'text'; html: string }
    | { type: 'video' }
    | { type: 'image'; index: number }
  export function placeMedia(html: string, media: { hasVideo: boolean; imageCount: number }): MediaSegment[]
  ```
  Split sanitized top-level blocks (`p`, `h2`, `h3`, nested allowed inline tags) and preserve the existing gap math: video after `ceil(blocks/2)`, image i after `round((i+1)*blocks/(k+1))`, video before image on shared gap, empty text yields only media.
- `Article.tsx` renders text segments as sanitized HTML via `dangerouslySetInnerHTML` inside the shared `.article-body` typography wrapper; remove `whitespace-pre-line`; paragraphs, H2/H3, bold, italic, links and `<q>` italic/padding styles render on the public page. Legacy plain text arrives as `<p>/<br>` from backend.

- [ ] **Step 1: Dispatch `test-author` for failing tests.**
  - video field shows caption only with a video, max 300, prefilled and propagated; editor hides/clears on remove; translation shows caption only when saved article has video; validation enforces max only with video; admin/API payload includes `video_caption`; public video object types/API mapping keep `caption`.
  - public `ArticleVideo` wraps both file and embed in `<figure>`, shows caption after player when non-empty and hides caption element when empty; style uses muted caption classes.
  - media placement HTML-block cases: nested inline tags, headings as blocks, empty/whitespace, same distribution outcomes; update old plain-newline expectations/fixtures to HTML blocks.
  - ArticleContent renders rich HTML markup (`h2`, `h3`, `strong`, `em`, `q`, external link attrs), legacy `<br>` paragraphs, and places video/images between HTML blocks; no `whitespace-pre-line` reliance.
- [ ] **Step 2: Implement types, caption controls, validation, public figure/caption, HTML placement and article rendering/CSS.**
- [ ] **Step 3: Verify** — `npm test`, `npm run lint`, `npm run build` in `frontend/`.

---

### Task 7: Full verification and review

- [ ] **Step 1:** Run backend formatting/checks: `gofmt -w` on changed Go files, then `go test ./...` and `go vet ./...` from `backend/`. Confirm no destructive integration tests ran unless approved.
- [ ] **Step 2:** Run frontend checks from `frontend/`: `npm test`, `npm run lint`, `npm run build`.
- [ ] **Step 3:** Dispatch `reviewer` with the scope above and the spec; read `.superpowers/reviews/*.txt`, fix findings, and rerun affected checks.
- [ ] **Step 4:** Report changed files, migration application needs, tests run/skipped (integration permission), and leave all changes uncommitted unless the user explicitly asks for commits.
