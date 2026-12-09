# Scheduled Publication — Design

An editor can postpone the publication of a new article, e.g. «завтра о 7:00». The article
goes live by itself at that time.

## Model

- A scheduled article is a **draft with `publish_at`** (TIMESTAMPTZ, null otherwise). No new
  status: drafts are already hidden from every public endpoint.
- `main_event` / `hero` of a scheduled article take effect at publication, so the current
  main article keeps its place until then.
- On publication: `status = published`, `published_at = publish_at`, `publish_at = NULL`.
  The planned time is used even when the server was down at that moment.
- Translations are queued on save as for any article, so they are ready by publication.

Migration `00021_news_publish_at.sql` only adds: the column, a check that `publish_at` is set
only on drafts, and a partial index. No existing data changes.

## Backend

- `models.News.PublishAt *time.Time`, `service.NewsInput.PublishAt *time.Time`.
- Admin request and response get `publish_at` (RFC 3339 or null); multipart forms get the
  same text field (empty means not scheduled). Public responses do not change.
- Rules (`errs.NewValidationError("publish_at", …)`):
  - only with status `draft` (or empty, which means draft on create);
  - must be in the future;
  - `text` is required, as for a published article (field `text`);
  - an article that is already published cannot be scheduled (update).
- `PUT` without `publish_at` (or with null) removes the schedule; status `published`
  publishes at once.
- `NewsRepo.ListDue(ctx, now time.Time) ([]*models.News, error)`: drafts with
  `publish_at <= now`, earliest first.
- `NewsRepo.PublishScheduled(ctx, news *models.News) (bool, error)`: publishes the draft in
  one transaction, clearing the previous holder of its flags. False, and nothing changed,
  when the article was edited, published or deleted after `news` was read (`updated_at` guard).
- `service.PublicationService` (`internal/service/publication.go`) over the interface
  `ScheduledNewsStore { ListDue; PublishScheduled }`:
  - `NewPublicationService(store ScheduledNewsStore, logger *slog.Logger) *PublicationService`;
  - `PublishDue(ctx) error`: publishes every due article; a failed one is logged and does not
    stop the others; only a `ListDue` failure is returned;
  - `Run(ctx, interval time.Duration)`: `PublishDue` at once, then every interval until ctx ends.
- `cmd/main.go` runs it every 10 seconds next to the other background jobs.

## Frontend (admin)

- `NewsFormValues.publish_at?: string | null`: ISO time; null means publish on save; an empty
  string means the switch is on but no time is picked (a validation error).
- `lib/schedule.ts`:
  - `tomorrowMorning(now = new Date()): string`: ISO time of tomorrow 07:00, local time;
  - `toLocalInput(iso: string): string`: `YYYY-MM-DDTHH:mm` in local time, `''` for an
    invalid value;
  - `fromLocalInput(value: string): string`: the ISO time, `''` for an invalid value.
- `components/admin/NewsScheduleField.tsx`, props `{ value: string | null; error?: string;
  onChange: (value: string | null) => void }`: the switch `#news-scheduled` «Відкласти публікацію»
  (turning it on picks tomorrow 07:00). When on, two controls:
  - `<input type="date" id="news-publish-date">`: any date;
  - the select `#news-publish-time` (shadcn `Select`) with the whole hours `00:00` … `23:00`. A saved
    time that is not a whole hour is kept and listed first.
  Changing one keeps the other; clearing the date gives `''` and the chosen hour stays selected.
- Editor: the field is shown for a new article and for drafts, not for published articles.
  With a schedule the payload has `status: 'draft'` and the submit button says «Запланувати»;
  without it `status: 'published'`, `publish_at: null`.
- `validateNewsPayload`: `errors.publish_at = 'Оберіть дату й час у майбутньому.'` for an empty,
  invalid or past time; text is required for a scheduled article too.
- Admin list: a draft with `publish_at` shows the status «Заплановано» and its planned time.
- Times are entered and shown in the time zone of the editor's device.
