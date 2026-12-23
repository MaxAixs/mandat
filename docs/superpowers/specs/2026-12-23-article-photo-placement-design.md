# Article photos: any orientation, placed by the author

Date: 2026-12-23. Status: approved by the user in chat ("the author must be able to place a photo wherever she wants").

## Goal

1. Portrait and landscape article photos are stored and shown whole, each with its caption and author below.
2. The author puts each photo at a chosen place of the text.

## Decisions

- **Orientation is automatic.** Article photos are scaled down to fit 1280×1600 without cropping or upscaling.
  Covers stay 1280×800, cropped: cards and social previews need that shape. Photos already stored cropped stay so.
- **A marker in the text** is its own block, `<figure data-photo="N"></figure>`, where N is the 1-based position in the
  article's photo list. One photo has at most one marker. It is part of the `text` HTML: no migration, no new API field.
- **A photo without a marker** is distributed automatically as before; a marker without a photo shows nothing.
- **Reordering or removing photos** in the editor renumbers the markers, also in every undo state, so undo never brings
  back another photo and typing can still be undone.
- **Translations hold no markers.** They are stripped before translating and on every translation save; a translated
  article gets the original's markers on read: after the same line (a block, or a part of a `<p>` between `<br>`s outside
  inline tags), splitting the `<p>` if needed; when the line counts differ, at the same share of the lines and never
  between a heading and its text.
- **Placing, moving or removing a photo never queues a translation.** Markers are not part of the source hash, and a save
  whose text differs only by markers, or by a line break that became a paragraph break at a marker (or back), keeps the
  automatic translations made from the previous text.
- A photo with a side over 20,000 px is refused as too large.
- The video keeps its automatic place in the middle of the text.

## Editor

The toolbar button «Фото» (article editor only) opens a panel with the article's photos: thumbnail, number, caption and
whether it is «у тексті» or «автоматично». Actions: «Поставити тут» (after the line with the caret; before it when the
caret is at its start), «Вище», «Нижче», «Прибрати з тексту». In the text a marker is a block with a thumbnail and the
label «Фото N»; it can be dragged to any place between lines and is undone like any other edit. A paragraph with line breaks
(older articles) is split at the line break, so a photo fits between any two lines.
