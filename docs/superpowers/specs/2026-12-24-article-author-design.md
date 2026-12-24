# Optional article author

Date: 2026-12-24. For articles written by the newsroom's own author: an optional field next to the source in the editor.

## Decisions

- **Field `author`** of an article: trimmed, at most `MaxAuthorLen` (100) characters, may always be empty, independent of `source`.
  Too long is a validation error on `author`. It is not translated, like the source and photo authors, and is not part of the source hash.
- **Database:** migration `00029_news_author.sql` adds `news.author TEXT NOT NULL DEFAULT ''` with a length check. Existing articles keep an empty author.
- **Backend:** `models.News.Author`, `service.NewsInput.Author`, `dto.NewsRequest.Author` (`author` in JSON and multipart),
  `author` in the admin response and in the public detail response; public lists do not carry it.
- **JSON-LD** of the article page: `"author": {"@type": "Person", "name": <author>}` when set, else the organization as before.
- **Editor:** input `news-author`, label «АВТОР», placeholder «Ім'я автора (необов'язково)», right after the source link.
  The source placeholder becomes «Назва видання». Validation: `errors.author`, «Ім'я автора має бути не довшим за 100 символів.»
- **Article page:** «Автор: Ім'я» (ru «Автор:», en «Author:») in the row under the title, before the source; either, both or none may be shown.
  Types: `NewsFormValues.author?`, `PublicNewsDetail.author?`, `AdminNews` through the form values, `ArticleDetail.author?`, `t.article.author`.
