# Article Rich Text Toolbar and Video Caption — Design

## Why

Article bodies are plain text today: editors type paragraphs into one textarea and cannot
mark up their material. The newsroom wants a text toolbar in the body field (bold, italic,
links, H2/H3 subheadings, quotes and an em dash), plus an optional caption under the
article video. Telegram/Threads embeds, tables and inline photos are out of scope for now.

## Scope

In scope:

1. A toolbar on the article text field with: bold, italic, link, H2, H3, quote, em dash.
2. Rich-text body storage and safe rendering on the public article page.
3. The same toolbar in the translation panel's text field.
4. An optional caption under the article video, editable in the article editor and
   translation panel and shown under the video on the public article page.
5. The same sanitized HTML in the server-rendered article page, so search engines see
   headings, links and quotes instead of literal tags.

Out of scope now:

- inserting photos in the body (the existing cover/photos fields stay as they are);
- Telegram and Threads embeds, YouTube embeds in the body (the existing video block stays
  the single video), tables;
- lists, underline, colours, font pickers, images inside rich text.

## Editor behaviour

The body field becomes a small rich-text editor with a toolbar above it. The article title
stays the page's only H1; the toolbar's two heading buttons are H2 (larger subheading) and
H3 (smaller subheading).

Toolbar buttons, each with an accessible label/tooltip:

| Button | Behaviour |
|---|---|
| Bold | Toggles `<strong>` on the selected text, or for the next typed text when there is no selection. |
| Italic | Toggles `<em>` the same way. |
| Link | Opens a small inline form with a URL field. With selected text the selection becomes the link; without a selection the URL is inserted as the link text. Empty URL removes a link at the caret/selection. Accepts `http://`, `https://`, `mailto:` and root-relative `/...` links; a bare domain gets `https://` prepended. The form is cancelled with Escape. |
| H2 / H3 | Turns the current block into `<h2>` / `<h3>`; pressing the active heading again returns it to a paragraph. |
| Quote | Wraps the selected text in Ukrainian guillemets inside an inline `<q>`: `<q>«text»</q>`, styled italic with small left/right padding so the quote has breathing room. With no selection it inserts `<q>«»</q>` and puts the caret between the guillemets. Outer straight or curly quotes of the selection are replaced by `«…»`, and text already in guillemets is not wrapped twice. Pressed inside a quote it removes the quote together with its guillemets. |
| Em dash | Inserts `—` at the caret, replacing a selection if there is one. It does not add spaces automatically. |

Bold, italic, H2, H3, quote and active links show their pressed state while the
caret/selection matches. Bold is disabled inside headings and italic inside quotes, because
that text already looks bold or italic. Escape in the link form closes only the form, not the
article dialog; Enter applies the link and does not submit the article. Pasting inserts plain text only (no foreign HTML). The editor is a lightweight
in-repo `contenteditable` component, not a new third-party editor dependency; the value
it emits is the allowlisted HTML described below.

The toolbar is shared by the main article editor and the translation editor, so both
fields behave identically.

## Stored format and safety

The existing `text` field name stays; after this change it holds a sanitized HTML fragment
using a small allowlist:

- elements: `p`, `br`, `strong`, `em`, `q`, `a` (with `href`), `h2`, `h3`;
- no classes, styles, event handlers or other elements.

Every save path (article create/update, translation save, AI translation completion)
sanitizes the text on the server with an allowlist built on `golang.org/x/net/html`
(already an indirect dependency). Unsafe or malformed URLs are dropped from `a`
elements; the link text remains. External links (`http`/`https`) get
`target="_blank" rel="noopener noreferrer"`; root-relative and `mailto:` links open
normally. HTML is also normalized on output so stored markup can never inject scripts.

Publication validation checks the visible text, not markup: a body of empty `<p></p>`
counts as empty (published articles still require text, drafts still do not).

### Legacy plain text

Existing articles and translations are plain text with newlines. A migration adds a
`text_format` column (`plain` default, `html` after a rich save) to `news` and
`news_translations`, so old rows are never rewritten destructively. On read, `plain`
rows are converted to escaped HTML (blank-line paragraphs, single newlines as `<br>`)
and returned as HTML; saving such an article with a changed text upgrades its format to
`html`, while a save that leaves the text alone keeps it `plain` and its translations done.
Old articles therefore keep their line breaks and look the same after deployment.

The public API keeps returning `text` in the same field, now as sanitized HTML. The
public article page renders it as HTML inside the existing article typography wrapper,
with styled headings, links and italic quotes. The article page HTML written by the backend
(`site/meta.go`) contains the escaped title and the same sanitized markup. The automatic placement of the article
video and existing photos must work on top-level HTML blocks instead of newline
paragraphs, keeping today's middle-of-text video and distributed-photo behaviour (lines
separated by `<br>` count too); media never stands between a subheading and its text.

## Video caption

The existing single video block (uploaded file or YouTube/Vimeo link) gets an optional
caption of up to 300 characters, the same limit as photo captions.

- Editor: a `ПІДПИС ДО ВІДЕО` field appears with the video block (when a video is being
  added or already exists). Removing the video clears the caption on the article and on
  every translation; saving an article without a video also clears any caption values.
  Saving a translation keeps the caption empty when the article has no video.
- Stored as `video_caption` on `news` and `news_translations`, so it can be translated
  like photo captions.
- API: article and translation payloads accept/return `video_caption`; the public
  article's `video` object carries the localized `caption`.
- Public page: the video is wrapped in a figure; when the caption is non-empty it is
  shown below the player in the same muted style as photo captions. Works for both
  uploaded video and YouTube/Vimeo embeds.

## Translations

`NewsTranslationPanel` uses the same rich-text editor for translated text. The
translation payload keeps HTML; saving sanitizes it with the same allowlist. The AI
translation request includes the video caption and instructs the translator to keep the
allowed markup tags and translate only their text; the worker sanitizes the returned
text and caption before saving. If the translator drops markup, the sanitized result is
wrapped into safe HTML paragraphs and saved as `text_format = 'html'`.

For a legacy `plain` source article the worker sends its read-normalized HTML text to
the translator, while the source hash keeps being computed from the stored source text
exactly as before, so existing translations are not all marked stale. AI-completed
translation rows are always stored with `text_format = 'html'`.

## Compatibility and defaults chosen here

- No existing content is migrated destructively; legacy plain text is converted on read.
- Quote is inline italic text with literal `«…»` and horizontal spacing, not a separate
  centered blockquote.
- The em dash button inserts only `—`, without automatic spaces.
- The video caption is optional and empty by default; max 300 characters.
- No new frontend or backend third-party packages are required.

## Acceptance checks

- Toolbar buttons format the selected text / block in the original editor and the
  translation editor; active states follow the selection; link form creates, edits and
  removes links; quote produces `<q>«…»</q>` in italic; the dash button inserts `—`.
- A saved rich article renders styled paragraphs, headings, bold, italic, links and
  quotes on the public page; script/style injection is stripped server-side; legacy
  plain-text articles still display line breaks.
- The server-rendered page source contains the article's real headings, links and quotes,
  with no escaped tags and no scripts.
- An article video (uploaded and embedded) can be saved with and without a caption; the
  caption appears under the video, is translated with the article and is sanitized.
- Empty markup does not satisfy the published-text requirement; drafts still save
  without text.
- Frontend: `npm test`, `npm run lint`, `npm run build`; backend: `gofmt -w`,
  `go test ./...`, `go vet ./...` (explicit permission needed for any destructive DB
  integration tests).
