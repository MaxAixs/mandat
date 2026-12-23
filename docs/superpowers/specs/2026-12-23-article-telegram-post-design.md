# Telegram post inside an article

Date: 2026-12-23. Requested by the user with a screenshot of another site: a Telegram post embedded in the article, and
below it a line that leads to the channel.

## Goal

An editor puts a Telegram post at a chosen place of the article text. The reader sees the post, which opens in Telegram,
and below it «Підписуйтеся на канал «Мандат» у Telegram» with a link to our channel.

## Decisions

- **A marker in the text**, like the photo markers: its own block `<figure data-telegram="CHANNEL/ID"></figure>`.
  CHANNEL is `[A-Za-z][A-Za-z0-9_]{3,31}`, ID is `[1-9][0-9]{0,9}`. No migration, no new API field. A figure with any
  other value is not a marker. One post has at most one marker per article: the first one stays.
  Telegram ignores the case of channel names, so they are stored in lower case.
- **Any public channel** may be embedded; the subscribe line always leads to `TELEGRAM_CHANNEL.url`.
- **Accepted links:** `t.me` or `telegram.me`, with or without `https://` (or `http://`) and `www.`, also `/s/CHANNEL/ID`, a trailing
  slash, a query or a hash. Everything else is refused: a channel without a post, private `t.me/c/...`, topic posts, invites.
- **Translations** treat it as a photo marker: stripped before translating, given back on read, never the reason for a
  new translation (so the SQL source hash skips it too).
- **A marker is not text:** an article with only a Telegram post cannot be published.
- **Public page:** an iframe `https://t.me/CHANNEL/ID?embed=1&userpic=true`, plus `&dark=1` in the dark theme. Telegram reports
  the height with `postMessage` (a JSON string `{"event":"resize","height":N}`); only messages from that frame and from
  `https://t.me` count. Until the height arrives, a link that opens the post stands there, so a blocked Telegram leaves no hole.
- **CSP:** `frame-src` gets `https://t.me`. No Telegram script runs on our pages.

## Backend

`internal/richtext`: `SanitizeHTML` keeps valid Telegram markers. The photo helpers now cover both kinds and are renamed:
`StripPhotos` → `StripMarkers`, `PlacePhotos` → `PlaceMarkers`, `SameWithoutPhotos` → `SameWithoutMarkers`. The SQL in
`repository/postgres/news.go` (source hash, original text for the markers) covers both kinds; hashes of existing texts stay the same.
`transport/http/site/shell.go`: the CSP.

## Frontend

- `src/lib/rich-text.ts`: `telegramMarker(post: string): string`; `parseTelegramPost(raw: string): string | null` returns
  `CHANNEL/ID`; `sanitizeEditorHtml` keeps the markers (only `CHANNEL/ID` valid as above).
- `src/lib/media-placement.ts`: a new segment `{ type: 'telegram'; post: string }` exactly at its marker, in marker order
  with marked photos at the same gap. The even spread of unmarked photos does not change.
- `src/components/ArticleTelegramPost.tsx`: default export, props `{ post: string }`.
- `src/i18n`: `article.telegramPost` (iframe title), `article.telegramOpen` (placeholder link), `article.telegramSubscribe`
  and `article.telegramChannel` (the line and its link), in uk, ru, en. Ukrainian: «Допис у Telegram»,
  «Відкрити допис у Telegram», «Підписуйтеся на», «канал «Мандат» у Telegram».
- `RichTextEditor`: a toolbar button «Telegram» next to «Фото», shown only when `photos` is given (the article text, not a
  translation), with `aria-expanded`. It opens a panel `role="group"`, `aria-label="Допис Telegram"`, with the input
  `aria-label="Посилання на допис Telegram"`, the button «Вставити» (also Enter; Escape closes) and the list of posts already in the
  text, each with «Вище», «Нижче», «Прибрати з тексту» (`aria-label="Вище: допис mandat_ua/1969"` and so on). The post goes
  after the line with the caret, as «Поставити тут» does. After inserting, the input empties and the panel stays open. A wrong link shows
  `role="alert"` and changes nothing. Inserting a post that is already in the text moves it.
- In the editor a marker is a block (`contenteditable="false"`, `draggable="true"`) with a `figcaption`
  `Telegram · t.me/CHANNEL/ID`. Click, drag, Backspace, Delete, undo and redo work as for photos.

## Out of scope

Checking that the post exists, turning pasted links into posts automatically, posts of private channels.
