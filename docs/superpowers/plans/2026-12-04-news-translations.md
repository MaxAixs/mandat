# Site Languages and News Translations Implementation Plan

> **For agentic workers:** execute task-by-task with TDD. Tests are written by the
> `test-author` opencode agent (`opencode run --agent test-author "<brief>"`), the
> primary session writes production code, `reviewer` reviews at the end.

**Goal:** УКР / РОС / ENG on the public site; news translated in the background by OpenAI
from the article's original language; translations editable in the admin panel.

**Spec:** `docs/superpowers/specs/2026-12-04-news-translations-design.md`

**Tech Stack:** Go, Gin, pgx, goose, openai-go v1.12 (Responses API), testify · React 19,
TypeScript, react-router v7, node:test.

## Global Constraints

- Layering as today: services own repository/translator interfaces; handlers never call
  OpenAI or the DB directly; logging only in services.
- Every service/repo function starts with `const fc = "<name>_<Func>"` and wraps with `%w`.
- `OPENAI_API_KEY` only from the environment; never logged, never in errors shown to admins.
- Saving an article never waits for or fails because of OpenAI.
- Migration 00020 only adds a table, a constraint and rows; applying it to the local DB and
  running repository integration tests need the user's explicit permission first.
- No per-sentinel error mapping tests.
- Primary never edits `*_test.go`, `*.test.ts(x)`, `testdata/`.
- Go helpers: plain functions below all methods, ordered by first call; no one-action
  wrappers.
- No commits/pushes without the user's command; backend and frontend are separate commits.

## Review Focus

- A stale translation never overwrites a newer original or a manual edit (conditional UPDATE).
- `SKIP LOCKED` claim and the claim lease: no row is translated twice concurrently; a crashed
  worker's rows come back.
- Public endpoints always return content (fallback to the original) and the correct `lang`.
- Search in `ru`/`en` uses translated titles with fallback; the trigram index is used.
- Switcher keeps path and query; every internal public link carries the prefix; `/admin`
  is never prefixed.
- Dictionary completeness is enforced by types.

## Tasks

### Task 1: Backend — data and repository
- [ ] Migration `00020_news_translations.sql` (constraint, table, indexes, backfill rows).
- [ ] Models: `Lang` (`uk|ru|en`, `Valid`), `TranslationStatus`, `Translation`; `News`
      gains `Translations map[Lang]*Translation` (admin reads only).
- [ ] Stubs with final signatures in `repository/postgres/translations.go`:
      `ResetTranslations` (on create/update, inside the article save), `SaveManual`,
      `Retranslate`, `ClaimPending`, `CompleteTranslation` (conditional), `FailTranslation`
      (backoff/failed); public reads take `lang` and `COALESCE` from the join.
- [ ] test-author: repository integration tests (backfill, reset rules incl. manual and
      language change, conditional complete, claim with `SKIP LOCKED` and lease, backoff to
      failed, cascade, localized list/home/hero/get/search with fallback). **Run only after
      the user allows the migration on the local DB.**
- [ ] Implement; `gofmt`, `go vet`, `go test ./...` (unit), integration on permission.

### Task 2: Backend — translator, worker, config
- [ ] Stubs: `internal/translator/openai` (`New(cfg)`, `Translate(ctx, from, to, in)`),
      `service.Translator`, `service.TranslationService` (`Run(ctx)`, `Notify()`,
      `translateOne`), config section `translation` + `OPENAI_API_KEY`.
- [ ] test-author: OpenAI client against `httptest` (request model/instructions/JSON
      schema, parse, status not completed, missing fields, 4xx permanent vs 429/5xx
      retryable); worker (claim → translate → complete, failure → backoff, permanent → failed,
      stale result discarded, no key → not started, `Notify` wakes the loop); config
      (defaults, key from env only, validation of intervals/batch).
- [ ] Implement; wire in `cmd/main.go` (`background.Go`), `config.yaml`, `.env.example`,
      `docker-compose.yaml`, README.

### Task 3: Backend — API
- [ ] Stubs: `lang` query parsing for public routes, `lang` field in public DTOs, admin
      `translations` in detail/list DTOs, routes `PUT …/translations/:lang`,
      `POST …/translations/:lang/retranslate`; `NewsService` calls `Notify` after saves.
- [ ] test-author: handler tests for `lang` (default, invalid 400, fallback `lang` in the
      response), admin translation endpoints (validation, original-language 400, 404, auth),
      service lifecycle (create/update reset, manual edit, retranslate, language change).
- [ ] Implement; full backend checks.

### Task 4: Frontend — i18n foundation and public site
- [ ] Stubs: `src/i18n/{uk,ru,en}.ts` + `Dictionary` type, `LanguageProvider`, `useLang`,
      `useLocalizedPath`, `useT`, localized route table in `App.tsx`, `lang` argument in the
      public API helpers and hooks, `LanguageSwitcher`.
- [ ] test-author: language from prefix, localized links in header/footer/cards, switcher
      keeps path and query and highlights the active language, `/admin` unprefixed,
      every public API call sends `lang=`, rubric labels and dates per language, dictionary
      completeness, `<html lang>`.
- [ ] Implement; write the `ru`/`en` dictionaries; `npm run lint`, `npm run build`, suites.

### Task 5: Frontend — admin
- [ ] Stubs: admin API `saveTranslation`, `retranslate`; types for translations; editor
      tabs; original-language checkboxes; list badges.
- [ ] test-author: checkboxes act as a single choice and send `language`; translation tabs
      show status/text, save manual edit, retranslate, disabled for an unsaved article;
      polling while pending; list badges.
- [ ] Implement; lint, build, suites.

### Task 6: Review and run
- [ ] `reviewer` → `.superpowers/reviews/2026-12-04-news-translations.txt`; fix findings
      (test fixes go back to `test-author`).
- [ ] With the user's permission: apply migration locally, restart the backend, watch the
      backlog translate, check `/ru` and `/en` in the browser.
