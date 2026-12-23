package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/maxaixs/mandat/backend/internal/models"
)

func TestNewsRepo_ListPublishedSitemap_HeadlinesAndDates(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()
	published := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)

	news := publishedNews("sitemap-translated", published)
	require.NoError(t, repo.Create(ctx, news))
	saveText(t, translations, news.ID, models.LangEN, "English headline")
	require.NoError(t, repo.Create(ctx, draftNews("sitemap-draft")))

	entries, err := repo.ListPublishedSitemap(ctx)
	require.NoError(t, err)

	require.Len(t, entries, 1)
	entry := entries[0]
	assert.Equal(t, []models.Lang{models.LangUA, models.LangEN}, entry.Langs)
	assert.Equal(t, map[models.Lang]string{
		models.LangUA: news.Title, models.LangEN: "English headline",
	}, entry.Titles)
	require.NotNil(t, entry.PublishedAt)
	assert.True(t, published.Equal(*entry.PublishedAt))
	assert.True(t, entry.UpdatedAt.After(published), "a later translation moves lastmod")
}

func TestNewsRepo_ListPublishedSitemap_WithoutTranslations(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	published := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	require.NoError(t, repo.Create(ctx, publishedNews("sitemap-plain", published)))

	entries, err := repo.ListPublishedSitemap(ctx)
	require.NoError(t, err)

	require.Len(t, entries, 1)
	assert.Equal(t, []models.Lang{models.LangUA}, entries[0].Langs)
	assert.True(t, published.Equal(entries[0].UpdatedAt))
}
