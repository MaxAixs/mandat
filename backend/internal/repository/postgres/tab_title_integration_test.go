package postgres_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/transport/http/site"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These integration tests use setupPool, which truncates the news table. They
// only run when DATABASE_URL is explicitly set by the caller; never set it here.

func tabTitleOfTranslation(t *testing.T, pool *pgxpool.Pool, newsID uuid.UUID, lang models.Lang) (title, tabTitle string) {
	t.Helper()

	err := pool.QueryRow(context.Background(), `
		SELECT title, tab_title FROM news_translations WHERE news_id = $1 AND lang = $2`,
		newsID, string(lang)).Scan(&title, &tabTitle)
	require.NoError(t, err)

	return title, tabTitle
}

func TestNewsRepo_TabTitleRoundTripAndLocalizedFallback(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()

	news := draftNews("tab-localized")
	news.TabTitle = "Оригінальна вкладка"
	require.NoError(t, repo.Create(ctx, news))

	got, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, "Оригінальна вкладка", got.TabTitle)

	updated := *news
	updated.TabTitle = "Оновлена вкладка"
	require.NoError(t, repo.Update(ctx, &updated))

	byID, err := repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.Equal(t, "Оновлена вкладка", byID.TabTitle)

	require.NoError(t, translations.SaveTranslation(ctx, news.ID, models.LangRU, models.TranslationText{
		Title:    "Російський заголовок",
		TabTitle: "Російська вкладка",
	}))
	require.NoError(t, translations.SaveTranslation(ctx, news.ID, models.LangEN, models.TranslationText{
		Title:    "English title",
		TabTitle: "",
	}))

	ru, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
	require.NoError(t, err)
	assert.Equal(t, "Російська вкладка", ru.TabTitle)

	en, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangEN)
	require.NoError(t, err)
	assert.Equal(t, "", en.TabTitle, "a done translation with an empty tab_title keeps it empty for its language")
	assert.Equal(t, "English title", en.Title)
	assert.Equal(t, "English title — МАНДАТ", site.ArticleMeta("", en, nil).Title,
		"an empty translated tab_title falls back to that language's own headline")

	ua, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangUA)
	require.NoError(t, err)
	assert.Equal(t, "Оновлена вкладка", ua.TabTitle, "without a done translation the original tab_title is used")

	listed, err := repo.ListPublished(ctx, models.ListFilter{Limit: 10, Lang: models.LangRU})
	require.NoError(t, err)
	assert.Empty(t, listed, "article is still a draft")

	published := *byID
	published.Status = models.StatusPublished
	now := time.Now().UTC()
	published.PublishedAt = &now
	published.UpdatedAt = now
	require.NoError(t, repo.Update(ctx, &published))

	listed, err = repo.ListPublished(ctx, models.ListFilter{Limit: 10, Lang: models.LangRU})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "Російська вкладка", listed[0].TabTitle)
}

func TestTranslationRepo_TabTitleListSaveClaimComplete(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()

	news := draftNews("tab-pipeline")
	news.TabTitle = "Оригінал вкладки"
	require.NoError(t, repo.Create(ctx, news))

	jobs, err := translations.ClaimTranslations(ctx, 10, time.Minute)
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	for _, job := range jobs {
		assert.Equal(t, "Оригінал вкладки", job.Source.TabTitle,
			"the claimed job must carry the original tab_title")
		assert.NotEmpty(t, job.SourceHash)
	}

	target := jobs[0]
	stored, err := translations.CompleteTranslation(ctx, target, models.TranslationText{
		Title:    "Перекладений заголовок",
		TabTitle: "Вкладка перекладу",
	})
	require.NoError(t, err)
	assert.True(t, stored)

	title, tabTitle := tabTitleOfTranslation(t, pool, news.ID, target.To)
	assert.Equal(t, "Перекладений заголовок", title)
	assert.Equal(t, "Вкладка перекладу", tabTitle)

	manualLang := jobs[1].To
	require.NoError(t, translations.SaveTranslation(ctx, news.ID, manualLang, models.TranslationText{
		Title:    "Ручний переклад",
		TabTitle: "Ручна вкладка",
	}))
	title, tabTitle = tabTitleOfTranslation(t, pool, news.ID, manualLang)
	assert.Equal(t, "Ручний переклад", title)
	assert.Equal(t, "Ручна вкладка", tabTitle)

	rows, err := translations.ListTranslations(ctx, []uuid.UUID{news.ID})
	require.NoError(t, err)
	require.Contains(t, rows, news.ID)
	require.Contains(t, rows[news.ID], target.To)
	assert.Equal(t, "Вкладка перекладу", rows[news.ID][target.To].TabTitle)
	assert.Equal(t, "Ручна вкладка", rows[news.ID][manualLang].TabTitle)
}

func TestTranslationRepo_ChangingTabTitleRequeuesAutomaticRowsOnly(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()

	news := draftNews("tab-requeue")
	news.TabTitle = "Перша вкладка"
	require.NoError(t, repo.Create(ctx, news))

	require.NoError(t, translations.SaveTranslation(ctx, news.ID, models.LangRU, models.TranslationText{
		Title:    "Ручний переклад",
		TabTitle: "Ручна вкладка",
	}))
	_, err := pool.Exec(ctx, `
		UPDATE news_translations SET status = 'done', manual = FALSE,
			title = 'Автоматичний переклад', tab_title = 'Автоматична вкладка'
		WHERE news_id = $1 AND lang = 'en'`, news.ID)
	require.NoError(t, err)

	changed := *news
	changed.TabTitle = "Друга вкладка"
	require.NoError(t, repo.Update(ctx, &changed))

	var enStatus models.TranslationStatus
	var enManual bool
	var enTitle, enTabTitle string
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT status, manual, title, tab_title FROM news_translations
		WHERE news_id = $1 AND lang = 'en'`, news.ID).Scan(&enStatus, &enManual, &enTitle, &enTabTitle))
	assert.Equal(t, models.TranslationPending, enStatus,
		"changing tab_title changes the source hash and requeues automatic translations")
	assert.False(t, enManual)

	ruTitle, ruTabTitle := tabTitleOfTranslation(t, pool, news.ID, models.LangRU)
	assert.Equal(t, "Ручний переклад", ruTitle)
	assert.Equal(t, "Ручна вкладка", ruTabTitle, "a manual translation keeps its text and tab title")
}

func TestNewsRepo_TabTitleCheckConstraint(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()

	news := draftNews("tab-too-long")
	news.TabTitle = strings.Repeat("ж", 121)
	err := repo.Create(ctx, news)
	require.Error(t, err, "the database must reject a tab_title longer than 120 characters")

	article := draftNews("tab-translation-too-long")
	require.NoError(t, repo.Create(ctx, article))
	err = translations.SaveTranslation(ctx, article.ID, models.LangRU, models.TranslationText{
		Title:    "Заголовок",
		TabTitle: strings.Repeat("ж", 121),
	})
	require.Error(t, err, "the database must reject a translation tab_title longer than 120 characters")
}
