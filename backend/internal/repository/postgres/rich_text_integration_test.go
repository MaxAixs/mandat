package postgres_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/richtext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These integration tests use setupPool, which truncates the news table. They
// only run when DATABASE_URL is explicitly set by the caller; never set it here.

// legacySourceHashSQL is the source hash as computed before video captions existed.
const legacySourceHashSQL = `md5(n.language || chr(31) || n.title || chr(31) || n.tab_title || chr(31) ||
	n.description || chr(31) || n.text || chr(31) || n.meta_description || chr(31) ||
	array_to_string(n.tags, chr(30)) || chr(31) || n.cover_caption || chr(31) ||
	array_to_string(n.image_captions, chr(30)))`

func captionedNews(slug string) *models.News {
	news := draftNews(slug)
	news.Text = "<h2>Розділ</h2><p><strong>Текст</strong></p>"
	news.TextFormat = models.TextFormatHTML
	news.Video = &models.Video{Kind: models.VideoKindEmbed, URL: "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ"}
	news.VideoCaption = "Підпис відео"

	return news
}

func storedRichText(t *testing.T, pool *pgxpool.Pool, newsID uuid.UUID) (text, format, caption string) {
	t.Helper()

	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT text, text_format, video_caption FROM news WHERE id = $1`, newsID).Scan(&text, &format, &caption))

	return text, format, caption
}

func storedTranslationRichText(
	t *testing.T,
	pool *pgxpool.Pool,
	newsID uuid.UUID,
	lang models.Lang,
) (format, caption string) {
	t.Helper()

	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT text_format, video_caption FROM news_translations WHERE news_id = $1 AND lang = $2`,
		newsID, string(lang)).Scan(&format, &caption))

	return format, caption
}

func TestNewsRepo_RichTextAndVideoCaptionRoundTrip(t *testing.T) {
	repo, _, pool := setupTranslationRepo(t)
	ctx := context.Background()
	news := captionedNews("rich-round-trip")
	require.NoError(t, repo.Create(ctx, news))

	got, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, news.Text, got.Text)
	assert.Equal(t, models.TextFormatHTML, got.TextFormat)
	assert.Equal(t, "Підпис відео", got.VideoCaption)

	got.VideoCaption = "Новий підпис"
	require.NoError(t, repo.Update(ctx, got))
	_, format, caption := storedRichText(t, pool, news.ID)
	assert.Equal(t, "html", format)
	assert.Equal(t, "Новий підпис", caption)
}

func TestNewsRepo_LegacyPlainTextIsNormalizedOnReadOnly(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()
	const raw = "Перший <script>alert(1)</script> & другий\nрядок\n\nАбзац"
	const want = "<p>Перший &lt;script&gt;alert(1)&lt;/script&gt; &amp; другий<br>рядок</p><p>Абзац</p>"
	news := draftNews("rich-legacy")
	news.Text = raw
	require.NoError(t, repo.Create(ctx, news))
	saveText(t, translations, news.ID, models.LangRU, "Переклад")
	_, err := pool.Exec(ctx, `UPDATE news_translations SET manual = FALSE WHERE news_id = $1 AND lang = 'ru'`, news.ID)
	require.NoError(t, err)

	got, err := repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.Equal(t, want, got.Text)
	assert.Equal(t, models.TextFormatHTML, got.TextFormat)

	require.NoError(t, repo.Update(ctx, news), "an unchanged original must not requeue translations")
	row := translationRows(t, pool, news.ID)[models.LangRU]
	assert.Equal(t, models.TranslationDone, row.status)
	var wantHash string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT `+legacySourceHashSQL+` FROM news n WHERE n.id = $1`, news.ID).Scan(&wantHash))
	assert.Equal(t, wantHash, row.sourceHash, "an empty caption must leave the hash as before")
	text, format, _ := storedRichText(t, pool, news.ID)
	assert.Equal(t, raw, text, "the stored legacy text must not be rewritten")
	assert.Equal(t, "plain", format)

	jobs, err := translations.ClaimTranslations(ctx, 10, time.Minute)
	require.NoError(t, err)
	require.NotEmpty(t, jobs)
	assert.Equal(t, want, jobs[0].Source.Text)
}

func TestNewsRepo_UpdateKeepsPlainStorageUnlessTheTextChanges(t *testing.T) {
	const raw = "Перший & другий\nрядок\n\nАбзац"
	tests := []struct {
		name       string
		slug       string
		stored     string
		text       string
		wantText   string
		wantFormat string
		wantStatus models.TranslationStatus
	}{
		{
			name:       "normalized form of the stored text",
			slug:       "rich-plain-kept",
			stored:     raw,
			text:       richtext.SanitizeHTML(richtext.PlainToHTML(raw)),
			wantText:   raw,
			wantFormat: "plain",
			wantStatus: models.TranslationDone,
		},
		{
			name:       "paragraph ending in a space",
			slug:       "rich-plain-trailing-space",
			stored:     "a \n\nb",
			text:       richtext.SanitizeHTML(richtext.PlainToHTML("a \n\nb")),
			wantText:   "a \n\nb",
			wantFormat: "plain",
			wantStatus: models.TranslationDone,
		},
		{
			name:       "indented later paragraph",
			slug:       "rich-plain-indented",
			stored:     "a\n\n  b",
			text:       richtext.SanitizeHTML(richtext.PlainToHTML("a\n\n  b")),
			wantText:   "a\n\n  b",
			wantFormat: "plain",
			wantStatus: models.TranslationDone,
		},
		{
			name:       "paragraph ending in a non-breaking space",
			slug:       "rich-plain-trailing-nbsp",
			stored:     "a\u00a0\n\nb",
			text:       richtext.SanitizeHTML(richtext.PlainToHTML("a\u00a0\n\nb")),
			wantText:   "a\u00a0\n\nb",
			wantFormat: "plain",
			wantStatus: models.TranslationDone,
		},
		{
			name:       "edited text",
			slug:       "rich-plain-edited",
			stored:     raw,
			text:       "<p>Новий текст</p>",
			wantText:   "<p>Новий текст</p>",
			wantFormat: "html",
			wantStatus: models.TranslationPending,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, translations, pool := setupTranslationRepo(t)
			ctx := context.Background()
			news := draftNews(tt.slug)
			news.Text = tt.stored
			require.NoError(t, repo.Create(ctx, news))
			saveText(t, translations, news.ID, models.LangRU, "Переклад")
			_, err := pool.Exec(ctx,
				`UPDATE news_translations SET manual = FALSE WHERE news_id = $1 AND lang = 'ru'`, news.ID)
			require.NoError(t, err)

			changed := *news
			changed.Text = tt.text
			changed.TextFormat = models.TextFormatHTML
			changed.Hero = true
			require.NoError(t, repo.Update(ctx, &changed))

			text, format, _ := storedRichText(t, pool, news.ID)
			assert.Equal(t, tt.wantText, text)
			assert.Equal(t, tt.wantFormat, format)
			assert.Equal(t, tt.wantStatus, translationRows(t, pool, news.ID)[models.LangRU].status)
		})
	}
}

func TestNewsRepo_LocalizedTextAndCaptionFallBackToOriginal(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()
	news := captionedNews("rich-localized")
	require.NoError(t, repo.Create(ctx, news))

	fallback, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
	require.NoError(t, err)
	assert.Equal(t, news.Text, fallback.Text)
	assert.Equal(t, news.VideoCaption, fallback.VideoCaption)

	require.NoError(t, translations.SaveTranslation(ctx, news.ID, models.LangRU, models.TranslationText{
		Title: "Заголовок", Text: "<p><em>Перевод</em></p>", VideoCaption: "Подпись",
	}))

	localized, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
	require.NoError(t, err)
	assert.Equal(t, "<p><em>Перевод</em></p>", localized.Text)
	assert.Equal(t, models.TextFormatHTML, localized.TextFormat)
	assert.Equal(t, "Подпись", localized.VideoCaption)
}

func TestTranslationRepo_VideoCaptionPipelineAndRemoval(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()
	news := captionedNews("rich-caption")
	require.NoError(t, repo.Create(ctx, news))

	jobs, err := translations.ClaimTranslations(ctx, 10, time.Minute)
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	for _, job := range jobs {
		assert.Equal(t, "Підпис відео", job.Source.VideoCaption)
		assert.Equal(t, news.Text, job.Source.Text)
	}

	stored, err := translations.CompleteTranslation(ctx, jobs[0], models.TranslationText{
		Title: "Auto", Text: "<p>Auto</p>", VideoCaption: "Auto caption",
	})
	require.NoError(t, err)
	require.True(t, stored)
	require.NoError(t, translations.SaveTranslation(ctx, news.ID, jobs[1].To, models.TranslationText{
		Title: "Manual", Text: "<p>Manual</p>", VideoCaption: "Manual caption",
	}))

	rows, err := translations.ListTranslations(ctx, []uuid.UUID{news.ID})
	require.NoError(t, err)
	assert.Equal(t, "Auto caption", rows[news.ID][jobs[0].To].VideoCaption)
	assert.Equal(t, "Manual caption", rows[news.ID][jobs[1].To].VideoCaption)
	for _, job := range jobs {
		format, _ := storedTranslationRichText(t, pool, news.ID, job.To)
		assert.Equal(t, "html", format)
	}

	removed := *news
	removed.Video = nil
	removed.VideoCaption = ""
	require.NoError(t, repo.Update(ctx, &removed))

	for _, job := range jobs {
		_, caption := storedTranslationRichText(t, pool, news.ID, job.To)
		assert.Empty(t, caption, "removing the video must clear the %s caption", job.To)
	}
}

func TestTranslationRepo_ChangingVideoCaptionRequeuesAutomaticRows(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()
	news := captionedNews("rich-caption-hash")
	require.NoError(t, repo.Create(ctx, news))
	saveText(t, translations, news.ID, models.LangRU, "Переклад")
	_, err := pool.Exec(ctx, `UPDATE news_translations SET manual = FALSE WHERE news_id = $1 AND lang = 'ru'`, news.ID)
	require.NoError(t, err)

	changed := *news
	changed.VideoCaption = "Інший підпис"
	require.NoError(t, repo.Update(ctx, &changed))

	assert.Equal(t, models.TranslationPending, translationRows(t, pool, news.ID)[models.LangRU].status)
}

func TestNewsRepo_VideoCaptionCheckConstraint(t *testing.T) {
	repo, _, _ := setupTranslationRepo(t)
	news := captionedNews("rich-caption-long")
	news.VideoCaption = strings.Repeat("ж", 301)

	require.Error(t, repo.Create(context.Background(), news))
}

const (
	photoMarker1 = `<figure data-photo="1"></figure>`
	photoMarker2 = `<figure data-photo="2"></figure>`

	telegramMarker = `<figure data-telegram="mandat_ua/1969"></figure>`
)

func TestTranslationRepo_ClaimedSourceHasNoPhotoMarkers(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()
	news := draftNews("photo-claim")
	news.Text = photoMarker1 + "<p>Перший</p>" + photoMarker2 + telegramMarker + "<p>Другий</p>"
	news.TextFormat = models.TextFormatHTML
	require.NoError(t, repo.Create(ctx, news))

	jobs, err := translations.ClaimTranslations(ctx, 10, time.Minute)

	require.NoError(t, err)
	require.Len(t, jobs, 2)
	for _, job := range jobs {
		assert.Equal(t, "<p>Перший</p><p>Другий</p>", job.Source.Text)
	}
}

func TestNewsRepo_PhotoMarkersDoNotRequeueTranslations(t *testing.T) {
	const plain = "<p>Перший</p><p>Другий</p>"
	tests := []struct {
		name string
		slug string
		from string
		to   string
		want models.TranslationStatus
	}{
		{"added", "photo-add", plain, "<p>Перший</p>" + photoMarker1 + "<p>Другий</p>", models.TranslationDone},
		{"moved", "photo-move", photoMarker1 + plain, plain + photoMarker1, models.TranslationDone},
		{"removed", "photo-remove", plain + photoMarker1, plain, models.TranslationDone},
		{"telegram added", "tg-add", plain, "<p>Перший</p>" + telegramMarker + "<p>Другий</p>", models.TranslationDone},
		{"telegram moved", "tg-move", telegramMarker + plain, plain + telegramMarker, models.TranslationDone},
		{"telegram removed", "tg-remove", plain + telegramMarker, plain, models.TranslationDone},
		{"text changed", "photo-text", photoMarker1 + plain, photoMarker1 + "<p>Новий</p>", models.TranslationPending},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, translations, pool := setupTranslationRepo(t)
			ctx := context.Background()
			news := draftNews(tt.slug)
			news.Text = tt.from
			news.TextFormat = models.TextFormatHTML
			require.NoError(t, repo.Create(ctx, news))
			saveText(t, translations, news.ID, models.LangRU, "Переклад")
			_, err := pool.Exec(ctx,
				`UPDATE news_translations SET manual = FALSE WHERE news_id = $1 AND lang = 'ru'`, news.ID)
			require.NoError(t, err)

			changed := *news
			changed.Text = tt.to
			require.NoError(t, repo.Update(ctx, &changed))

			assert.Equal(t, tt.want, translationRows(t, pool, news.ID)[models.LangRU].status)
			text, _, _ := storedRichText(t, pool, news.ID)
			assert.Equal(t, tt.to, text, "the original keeps its markers")
		})
	}
}

func TestNewsRepo_TranslatedReadsGetTheOriginalPhotoMarkers(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()
	news := publishedNews("photo-localized", time.Now().UTC().Add(-time.Hour))
	news.Hero = true
	news.Text = "<p>Перший</p>" + photoMarker1 + telegramMarker + "<p>Другий</p>"
	news.TextFormat = models.TextFormatHTML
	require.NoError(t, repo.Create(ctx, news))
	require.NoError(t, translations.SaveTranslation(ctx, news.ID, models.LangRU, models.TranslationText{
		Title: "Заголовок", Text: "<p>Первый</p><p>Второй</p>",
	}))
	want := "<p>Первый</p>" + photoMarker1 + telegramMarker + "<p>Второй</p>"

	detail, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
	require.NoError(t, err)
	assert.Equal(t, want, detail.Text)

	list, err := repo.ListPublished(ctx, models.ListFilter{Limit: 10, Lang: models.LangRU})
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, want, list[0].Text)

	hero, err := repo.GetHero(ctx, models.LangRU)
	require.NoError(t, err)
	require.NotNil(t, hero)
	assert.Equal(t, want, hero.Text)

	for _, lang := range []models.Lang{models.LangUA, models.LangEN} {
		original, err := repo.GetLocalizedBySlug(ctx, news.Slug, lang)
		require.NoError(t, err)
		assert.Equal(t, news.Text, original.Text, "%s shows the original with its own markers", lang)
	}
}

func TestNewsRepo_PlacingPhotosBetweenLinesDoesNotRequeueTranslations(t *testing.T) {
	const (
		legacy      = "Перший\nДругий\nТретій"
		lines       = "<p>Перший<br>Другий<br>Третій</p>"
		afterFirst  = "<p>Перший</p>" + photoMarker1 + "<p>Другий<br>Третій</p>"
		afterSecond = "<p>Перший<br>Другий</p>" + photoMarker1 + "<p>Третій</p>"
		removed     = "<p>Перший<br>Другий</p><p>Третій</p>"
		reworded    = "<p>Перший</p>" + photoMarker1 + "<p>Інший<br>Третій</p>"
		translated  = "<p>Первый<br>Второй<br>Третий</p>"
		read1       = "<p>Первый</p>" + photoMarker1 + "<p>Второй<br>Третий</p>"
		read2       = "<p>Первый<br>Второй</p>" + photoMarker1 + "<p>Третий</p>"
		withPost    = "<p>Перший</p>" + telegramMarker + "<p>Другий<br>Третій</p>"
		readPost    = "<p>Первый</p>" + telegramMarker + "<p>Второй<br>Третий</p>"
	)
	const (
		done    = models.TranslationDone
		pending = models.TranslationPending
	)

	tests := []struct {
		name     string
		slug     string
		from     string
		format   models.TextFormat
		to       string
		newTitle string
		// The row before the save: its status, and whether it was made from an older original.
		status models.TranslationStatus
		stale  bool
		want   models.TranslationStatus
		read   string // the localized text, checked for a done translation
	}{
		{"legacy plain text", "split-plain", legacy, models.TextFormatPlain, afterFirst, "", done, false, done, read1},
		{"html line breaks", "split-html", lines, models.TextFormatHTML, afterSecond, "", done, false, done, read2},
		{"moved", "split-move", afterFirst, models.TextFormatHTML, afterSecond, "", done, false, done, read2},
		{"removed", "split-remove", afterSecond, models.TextFormatHTML, removed, "", done, false, done, ""},
		{"telegram post", "split-tg", lines, models.TextFormatHTML, withPost, "", done, false, done, readPost},
		{"telegram post removed", "split-tg-remove", withPost, models.TextFormatHTML,
			"<p>Перший</p><p>Другий<br>Третій</p>", "", done, false, done, ""},
		{"with a new title", "split-title", lines, models.TextFormatHTML, afterFirst, "Новий", done, false, pending, ""},
		{"with a new word", "split-word", lines, models.TextFormatHTML, reworded, "", done, false, pending, ""},
		{"already stale", "split-stale", lines, models.TextFormatHTML, afterFirst, "", done, true, pending, ""},
		{"already pending", "split-pending", lines, models.TextFormatHTML, afterFirst, "", pending, false, pending, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, translations, pool := setupTranslationRepo(t)
			ctx := context.Background()
			news := draftNews(tt.slug)
			news.Text = tt.from
			news.TextFormat = tt.format
			require.NoError(t, repo.Create(ctx, news))
			require.NoError(t, translations.SaveTranslation(ctx, news.ID, models.LangRU, models.TranslationText{
				Title: "Заголовок", Text: translated,
			}))
			_, err := pool.Exec(ctx, `UPDATE news_translations SET manual = FALSE, status = $2,
				source_hash = CASE WHEN $3 THEN 'stale' ELSE source_hash END
				WHERE news_id = $1 AND lang = 'ru'`, news.ID, string(tt.status), tt.stale)
			require.NoError(t, err)

			changed := *news
			changed.Text = tt.to
			changed.TextFormat = models.TextFormatHTML
			if tt.newTitle != "" {
				changed.Title = tt.newTitle
			}
			require.NoError(t, repo.Update(ctx, &changed))
			assert.Equal(t, tt.want, translationRows(t, pool, news.ID)[models.LangRU].status, "after the save")

			flagged := changed
			flagged.Hero = true
			require.NoError(t, repo.Update(ctx, &flagged))
			assert.Equal(t, tt.want, translationRows(t, pool, news.ID)[models.LangRU].status,
				"after a later unrelated change")

			if tt.read != "" {
				got, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
				require.NoError(t, err)
				assert.Equal(t, tt.read, got.Text)
			}
		})
	}
}
