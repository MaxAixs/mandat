package postgres_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	newsrepo "github.com/maxaixs/mandat/backend/internal/repository/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These integration tests use setupPool, which truncates the news table. They
// only run when DATABASE_URL is explicitly set by the caller; never set it here.

func setupTranslationRepo(t *testing.T) (*newsrepo.NewsRepo, *newsrepo.TranslationRepo, *pgxpool.Pool) {
	t.Helper()

	pool := setupPool(t)

	return newsrepo.NewNewsRepo(pool), newsrepo.NewTranslationRepo(pool), pool
}

// translationRow is the persistent state of one translation row.
type translationRow struct {
	lang        models.Lang
	title       string
	description string
	text        string
	status      models.TranslationStatus
	manual      bool
	attempts    int
	nextTryAt   time.Time
	sourceHash  string
	errText     string
}

func translationRows(t *testing.T, pool *pgxpool.Pool, newsID uuid.UUID) map[models.Lang]translationRow {
	t.Helper()

	rows, err := pool.Query(context.Background(), `
		SELECT lang, title, description, text, status, manual, attempts,
		       next_try_at, source_hash, error
		FROM news_translations WHERE news_id = $1`, newsID)
	require.NoError(t, err)
	defer rows.Close()

	result := map[models.Lang]translationRow{}
	for rows.Next() {
		var row translationRow
		require.NoError(t, rows.Scan(
			&row.lang, &row.title, &row.description, &row.text, &row.status,
			&row.manual, &row.attempts, &row.nextTryAt, &row.sourceHash, &row.errText,
		))
		result[row.lang] = row
	}
	require.NoError(t, rows.Err())

	return result
}

func seedArticleWithLanguage(t *testing.T, repo *newsrepo.NewsRepo, slug, language string) *models.News {
	t.Helper()

	news := draftNews(slug)
	news.Language = language
	require.NoError(t, repo.Create(context.Background(), news))

	return news
}

func saveText(t *testing.T, repo *newsrepo.TranslationRepo, newsID uuid.UUID, lang models.Lang, title string) {
	t.Helper()

	err := repo.SaveTranslation(context.Background(), newsID, lang, models.TranslationText{
		Title: title, Description: "Опис перекладу", Text: "Текст перекладу",
	})
	require.NoError(t, err)
}

func setRowDue(t *testing.T, pool *pgxpool.Pool, newsID uuid.UUID, lang models.Lang, at time.Time) {
	t.Helper()

	_, err := pool.Exec(context.Background(), `
		UPDATE news_translations SET next_try_at = $3 WHERE news_id = $1 AND lang = $2`,
		newsID, string(lang), at)
	require.NoError(t, err)
}

func TestTranslationRepo_CreateQueuesTheTwoMissingLanguages(t *testing.T) {
	tests := []struct {
		name     string
		original string
		want     []models.Lang
	}{
		{"ukrainian original", "ua", []models.Lang{models.LangRU, models.LangEN}},
		{"english original", "en", []models.Lang{models.LangUA, models.LangRU}},
		{"russian original", "ru", []models.Lang{models.LangUA, models.LangEN}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, _, pool := setupTranslationRepo(t)
			news := seedArticleWithLanguage(t, repo, "article-"+tt.original, tt.original)

			rows := translationRows(t, pool, news.ID)

			require.Len(t, rows, 2)
			for _, lang := range tt.want {
				row, ok := rows[lang]
				require.True(t, ok, "a pending %s row must be created", lang)
				assert.Equal(t, models.TranslationPending, row.status)
				assert.False(t, row.manual)
				assert.Zero(t, row.attempts)
			}
			assert.NotContains(t, rows, models.Lang(tt.original),
				"there is never a translation row for the original language")
		})
	}
}

func TestTranslationRepo_OriginalChangeKeepsDoneAndManualRows(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()
	news := seedArticleWithLanguage(t, repo, "lifecycle", "ua")
	saveText(t, translations, news.ID, models.LangRU, "Російський переклад")

	before := translationRows(t, pool, news.ID)
	require.Equal(t, models.TranslationDone, before[models.LangRU].status)
	require.True(t, before[models.LangRU].manual)

	// Saving the same original text and language leaves both rows as they were.
	unchanged := *news
	require.NoError(t, repo.Update(ctx, &unchanged))
	afterUnchanged := translationRows(t, pool, news.ID)
	assert.Equal(t, models.TranslationDone, afterUnchanged[models.LangRU].status)
	assert.Equal(t, before[models.LangRU].title, afterUnchanged[models.LangRU].title)

	// Changing the original text resets the automatic row but not the manual one.
	changed := *news
	changed.Text = "Новий текст оригіналу"
	require.NoError(t, repo.Update(ctx, &changed))
	afterChange := translationRows(t, pool, news.ID)
	assert.Equal(t, models.TranslationDone, afterChange[models.LangRU].status,
		"a manual row is not reset")
	assert.Equal(t, before[models.LangRU].title, afterChange[models.LangRU].title,
		"a manual row keeps its title")
	assert.Equal(t, models.TranslationPending, afterChange[models.LangEN].status,
		"the automatic row is reset")
	assert.Zero(t, afterChange[models.LangEN].attempts)
}

func TestTranslationRepo_ChangingOriginalLanguageMovesPendingRow(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()
	news := seedArticleWithLanguage(t, repo, "language-change", "ua")
	saveText(t, translations, news.ID, models.LangRU, "Російський переклад")

	changed := *news
	changed.Language = "ru"
	require.NoError(t, repo.Update(ctx, &changed))

	rows := translationRows(t, pool, news.ID)
	assert.NotContains(t, rows, models.LangRU, "the new original must not have a translation row")
	uk, ok := rows[models.LangUA]
	require.True(t, ok, "the old original must get a pending row")
	assert.Equal(t, models.TranslationPending, uk.status)
	assert.False(t, uk.manual)
	assert.Zero(t, uk.attempts)
}

func TestTranslationRepo_SaveTranslationAndRetranslate(t *testing.T) {
	t.Run("manual save", func(t *testing.T) {
		repo, translations, pool := setupTranslationRepo(t)
		news := seedArticleWithLanguage(t, repo, "manual-save", "ua")

		err := translations.SaveTranslation(context.Background(), news.ID, models.LangEN,
			models.TranslationText{Title: "English title", Description: "English description", Text: "English text"})

		require.NoError(t, err)
		row := translationRows(t, pool, news.ID)[models.LangEN]
		assert.Equal(t, models.TranslationDone, row.status)
		assert.True(t, row.manual)
		assert.Equal(t, "English title", row.title)
		assert.Equal(t, "English description", row.description)
		assert.Equal(t, "English text", row.text)
	})

	t.Run("unknown article", func(t *testing.T) {
		_, translations, _ := setupTranslationRepo(t)

		err := translations.SaveTranslation(context.Background(), uuid.New(), models.LangEN,
			models.TranslationText{Title: "Title"})

		require.Error(t, err)
		assert.True(t, errors.Is(err, errs.ErrNewsNotFound))
	})

	t.Run("retranslate drops manual text", func(t *testing.T) {
		repo, translations, pool := setupTranslationRepo(t)
		news := seedArticleWithLanguage(t, repo, "retranslate", "ua")
		saveText(t, translations, news.ID, models.LangRU, "Старий переклад")

		_, err := pool.Exec(context.Background(), `
			UPDATE news_translations SET attempts = 7, error = 'old error'
			WHERE news_id = $1 AND lang = 'ru'`, news.ID)
		require.NoError(t, err)

		require.NoError(t, translations.Retranslate(context.Background(), news.ID, models.LangRU))

		row := translationRows(t, pool, news.ID)[models.LangRU]
		assert.Equal(t, models.TranslationPending, row.status)
		assert.False(t, row.manual)
		assert.Zero(t, row.attempts)
		assert.Empty(t, row.errText)
		assert.WithinDuration(t, time.Now(), row.nextTryAt, time.Minute)
	})

	t.Run("retranslate unknown article", func(t *testing.T) {
		_, translations, _ := setupTranslationRepo(t)

		err := translations.Retranslate(context.Background(), uuid.New(), models.LangRU)

		require.Error(t, err)
		assert.True(t, errors.Is(err, errs.ErrNewsNotFound))
	})
}

func TestTranslationRepo_ClaimTranslationsQueue(t *testing.T) {
	t.Run("due pending rows oldest first with source data", func(t *testing.T) {
		repo, translations, pool := setupTranslationRepo(t)
		ctx := context.Background()
		older := seedArticleWithLanguage(t, repo, "claim-older", "ua")
		newer := seedArticleWithLanguage(t, repo, "claim-newer", "ua")
		setRowDue(t, pool, older.ID, models.LangRU, time.Now().Add(-2*time.Hour))
		setRowDue(t, pool, newer.ID, models.LangRU, time.Now().Add(-time.Hour))
		setRowDue(t, pool, newer.ID, models.LangEN, time.Now().Add(time.Hour)) // not due

		jobs, err := translations.ClaimTranslations(ctx, 2, 5*time.Minute)

		require.NoError(t, err)
		require.Len(t, jobs, 2)
		assert.Equal(t, older.ID, jobs[0].NewsID, "the oldest due row comes first")
		assert.Equal(t, models.LangUA, jobs[0].From)
		assert.Equal(t, models.LangRU, jobs[0].To)
		assert.NotEmpty(t, jobs[0].SourceHash)
		assert.Equal(t, "Тестовий заголовок", jobs[0].Source.Title)
		assert.Equal(t, "<p>Повний текст</p>", jobs[0].Source.Text)
		assert.Zero(t, jobs[0].Attempts)
		assert.Equal(t, newer.ID, jobs[1].NewsID)
	})

	t.Run("done and not-due rows stay out of the claim", func(t *testing.T) {
		repo, translations, pool := setupTranslationRepo(t)
		ctx := context.Background()
		done := seedArticleWithLanguage(t, repo, "claim-done", "ua")
		saveText(t, translations, done.ID, models.LangRU, "Готовий переклад")
		later := seedArticleWithLanguage(t, repo, "claim-later", "ua")
		setRowDue(t, pool, done.ID, models.LangEN, time.Now().Add(time.Hour))
		setRowDue(t, pool, later.ID, models.LangRU, time.Now().Add(time.Hour))
		setRowDue(t, pool, later.ID, models.LangEN, time.Now().Add(time.Hour))

		jobs, err := translations.ClaimTranslations(ctx, 10, time.Minute)

		require.NoError(t, err)
		assert.Empty(t, jobs)
	})

	t.Run("a leased row is not claimed twice before the lease passes", func(t *testing.T) {
		repo, translations, pool := setupTranslationRepo(t)
		ctx := context.Background()
		news := seedArticleWithLanguage(t, repo, "claim-lease", "ua")
		setRowDue(t, pool, news.ID, models.LangRU, time.Now().Add(-time.Hour))
		setRowDue(t, pool, news.ID, models.LangEN, time.Now().Add(time.Hour))

		first, err := translations.ClaimTranslations(ctx, 1, time.Hour)
		require.NoError(t, err)
		require.Len(t, first, 1)

		second, err := translations.ClaimTranslations(ctx, 1, time.Hour)
		require.NoError(t, err)
		assert.Empty(t, second, "the lease hides a claimed row from the next claim")

		setRowDue(t, pool, news.ID, models.LangRU, time.Now().Add(-time.Second))
		again, err := translations.ClaimTranslations(ctx, 1, time.Hour)
		require.NoError(t, err)
		require.Len(t, again, 1, "a crashed worker's row becomes claimable after the lease")
		assert.Equal(t, first[0].NewsID, again[0].NewsID)
	})

	t.Run("two concurrent claims never return the same row", func(t *testing.T) {
		repo, translations, pool := setupTranslationRepo(t)
		for i := range 4 {
			news := seedArticleWithLanguage(t, repo, "claim-concurrent-"+string(rune('a'+i)), "ua")
			setRowDue(t, pool, news.ID, models.LangRU, time.Now().Add(-time.Hour))
		}

		start := make(chan struct{})
		results := make(chan []*models.TranslationJob, 2)
		errsCh := make(chan error, 2)
		var wg sync.WaitGroup
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				jobs, err := translations.ClaimTranslations(context.Background(), 2, 5*time.Minute)
				errsCh <- err
				results <- jobs
			}()
		}
		close(start)
		wg.Wait()
		close(results)
		close(errsCh)

		for err := range errsCh {
			require.NoError(t, err)
		}
		claimed := map[uuid.UUID]bool{}
		total := 0
		for jobs := range results {
			for _, job := range jobs {
				assert.False(t, claimed[job.NewsID], "SKIP LOCKED must not hand the same row twice")
				claimed[job.NewsID] = true
				total++
			}
		}
		assert.Equal(t, 4, total)
	})
}

func TestTranslationRepo_CompleteTranslationIsConditional(t *testing.T) {
	t.Run("success stores the result", func(t *testing.T) {
		repo, translations, pool := setupTranslationRepo(t)
		ctx := context.Background()
		news := seedArticleWithLanguage(t, repo, "complete-success", "ua")
		jobs, err := translations.ClaimTranslations(ctx, 1, time.Minute)
		require.NoError(t, err)
		require.Len(t, jobs, 1)

		stored, err := translations.CompleteTranslation(ctx, jobs[0], models.TranslationText{
			Title: "Новий заголовок", Description: "Новий опис", Text: "Новий текст",
		})

		require.NoError(t, err)
		assert.True(t, stored)
		row := translationRows(t, pool, news.ID)[jobs[0].To]
		assert.Equal(t, models.TranslationDone, row.status)
		assert.False(t, row.manual)
		assert.Equal(t, "Новий заголовок", row.title)
	})

	t.Run("changed original discards the result", func(t *testing.T) {
		repo, translations, pool := setupTranslationRepo(t)
		ctx := context.Background()
		news := seedArticleWithLanguage(t, repo, "complete-stale", "ua")
		jobs, err := translations.ClaimTranslations(ctx, 1, time.Minute)
		require.NoError(t, err)
		require.Len(t, jobs, 1)

		changed := *news
		changed.Text = "Нова версія оригіналу"
		require.NoError(t, repo.Update(ctx, &changed))

		stored, err := translations.CompleteTranslation(ctx, jobs[0], models.TranslationText{Title: "Застарілий переклад"})
		require.NoError(t, err)
		assert.False(t, stored)
		row := translationRows(t, pool, news.ID)[jobs[0].To]
		assert.Empty(t, row.title, "a stale result must not be stored")
		assert.Equal(t, models.TranslationPending, row.status)
	})

	t.Run("manual row discards the result", func(t *testing.T) {
		repo, translations, pool := setupTranslationRepo(t)
		ctx := context.Background()
		news := seedArticleWithLanguage(t, repo, "complete-manual", "ua")
		jobs, err := translations.ClaimTranslations(ctx, 1, time.Minute)
		require.NoError(t, err)
		require.Len(t, jobs, 1)
		saveText(t, translations, news.ID, jobs[0].To, "Вручну виправлений переклад")

		stored, err := translations.CompleteTranslation(ctx, jobs[0], models.TranslationText{Title: "Автоматичний переклад"})

		require.NoError(t, err)
		assert.False(t, stored)
		row := translationRows(t, pool, news.ID)[jobs[0].To]
		assert.Equal(t, "Вручну виправлений переклад", row.title)
		assert.True(t, row.manual)
	})
}

func TestTranslationRepo_RetryAndFailRespectStaleClaims(t *testing.T) {
	t.Run("retry and fail store their state", func(t *testing.T) {
		repo, translations, pool := setupTranslationRepo(t)
		ctx := context.Background()
		news := seedArticleWithLanguage(t, repo, "retry-state", "ua")
		jobs, err := translations.ClaimTranslations(ctx, 1, time.Minute)
		require.NoError(t, err)
		require.Len(t, jobs, 1)
		nextTry := time.Now().Add(5 * time.Minute).Truncate(time.Second)

		require.NoError(t, translations.RetryTranslation(ctx, jobs[0], nextTry, "timed out"))
		retried := translationRows(t, pool, news.ID)[jobs[0].To]
		assert.Equal(t, 1, retried.attempts)
		assert.Equal(t, "timed out", retried.errText)
		assert.WithinDuration(t, nextTry, retried.nextTryAt, time.Second)

		require.NoError(t, translations.FailTranslation(ctx, jobs[0], "gave up"))
		failed := translationRows(t, pool, news.ID)[jobs[0].To]
		assert.Equal(t, models.TranslationFailed, failed.status)
		assert.Equal(t, "gave up", failed.errText)
	})

	t.Run("a changed original makes both updates no-ops", func(t *testing.T) {
		repo, translations, pool := setupTranslationRepo(t)
		ctx := context.Background()
		news := seedArticleWithLanguage(t, repo, "retry-stale", "ua")
		jobs, err := translations.ClaimTranslations(ctx, 1, time.Minute)
		require.NoError(t, err)
		require.Len(t, jobs, 1)

		changed := *news
		changed.Text = "Оновлений оригінал"
		require.NoError(t, repo.Update(ctx, &changed))
		before := translationRows(t, pool, news.ID)[jobs[0].To]

		require.NoError(t, translations.RetryTranslation(ctx, jobs[0], time.Now().Add(time.Hour), "late error"))
		afterRetry := translationRows(t, pool, news.ID)[jobs[0].To]
		assert.Equal(t, before.attempts, afterRetry.attempts)
		assert.Equal(t, before.errText, afterRetry.errText)
		assert.WithinDuration(t, before.nextTryAt, afterRetry.nextTryAt, time.Second)

		require.NoError(t, translations.FailTranslation(ctx, jobs[0], "stale failure"))
		afterFail := translationRows(t, pool, news.ID)[jobs[0].To]
		assert.Equal(t, models.TranslationPending, afterFail.status)
		assert.Empty(t, afterFail.errText)
	})
}

func TestTranslationRepo_DeletingArticleCascadesToTranslations(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()
	news := seedArticleWithLanguage(t, repo, "cascade", "ua")
	saveText(t, translations, news.ID, models.LangRU, "Переклад")

	require.NoError(t, repo.Delete(ctx, news.ID))

	assert.Empty(t, translationRows(t, pool, news.ID))
}

func TestTranslationRepo_LocalizedReadsReplaceTextsOrFallBack(t *testing.T) {
	t.Run("list and home use the done translation or the original", func(t *testing.T) {
		repo, translations, _ := setupTranslationRepo(t)
		ctx := context.Background()
		published := publishedNews("localized-list", time.Now().UTC().Add(-time.Hour))
		require.NoError(t, repo.Create(ctx, published))
		saveText(t, translations, published.ID, models.LangRU, "Російська назва")

		ruItems, err := repo.ListPublished(ctx, models.ListFilter{Limit: 10, Lang: models.LangRU})
		require.NoError(t, err)
		require.Len(t, ruItems, 1)
		assert.Equal(t, "Російська назва", ruItems[0].Title)
		assert.Equal(t, string(models.LangRU), ruItems[0].Language)

		enItems, err := repo.ListPublished(ctx, models.ListFilter{Limit: 10, Lang: models.LangEN})
		require.NoError(t, err)
		require.Len(t, enItems, 1)
		assert.Equal(t, published.Title, enItems[0].Title, "a pending translation falls back to the original")
		assert.Equal(t, published.Language, enItems[0].Language)

		home, err := repo.ListHomeFeed(ctx, models.ListFilter{Limit: 10, Lang: models.LangRU})
		require.NoError(t, err)
		require.Len(t, home, 1)
		assert.Equal(t, "Російська назва", home[0].Title)
		assert.Equal(t, string(models.LangRU), home[0].Language)
	})

	t.Run("hero, detail and search respect the language", func(t *testing.T) {
		repo, translations, _ := setupTranslationRepo(t)
		ctx := context.Background()
		hero := publishedNews("localized-hero", time.Now().UTC().Add(-time.Hour))
		hero.Hero = true
		require.NoError(t, repo.Create(ctx, hero))
		saveText(t, translations, hero.ID, models.LangEN, "English hero title")

		got, err := repo.GetHero(ctx, models.LangEN)
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, "English hero title", got.Title)
		assert.Equal(t, string(models.LangEN), got.Language)

		detail, err := repo.GetLocalizedBySlug(ctx, hero.Slug, models.LangRU)
		require.NoError(t, err)
		assert.Equal(t, hero.Title, detail.Title, "a missing ru translation falls back to the original")
		assert.Equal(t, hero.Language, detail.Language)

		byTranslation, err := repo.SearchPublished(ctx, "English hero", models.LangEN, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{hero.Slug}, searchResultSlugs(byTranslation))

		byOriginal, err := repo.SearchPublished(ctx, hero.Title, models.LangRU, 10)
		require.NoError(t, err)
		assert.Equal(t, []string{hero.Slug}, searchResultSlugs(byOriginal),
			"without a done ru translation the original title is searchable")
	})
}

func TestTranslationRepo_ListTranslationsKeysRowsByIDAndLang(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()
	first := seedArticleWithLanguage(t, repo, "list-translations-first", "ua")
	second := seedArticleWithLanguage(t, repo, "list-translations-second", "ua")
	saveText(t, translations, first.ID, models.LangRU, "Переклад第一")

	// Create queues rows for both articles; remove the second one's rows.
	_, err := pool.Exec(ctx, "DELETE FROM news_translations WHERE news_id = $1", second.ID)
	require.NoError(t, err)

	unknown := uuid.New()
	rows, err := translations.ListTranslations(ctx, []uuid.UUID{first.ID, second.ID, unknown})

	require.NoError(t, err)
	require.Contains(t, rows, first.ID)
	require.Contains(t, rows[first.ID], models.LangRU)
	assert.Equal(t, "Переклад第一", rows[first.ID][models.LangRU].Title)
	assert.NotContains(t, rows, second.ID, "an article without rows must be absent")
	assert.NotContains(t, rows, unknown)
}
