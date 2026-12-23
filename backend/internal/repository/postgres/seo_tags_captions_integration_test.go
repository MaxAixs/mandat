package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/models"
	newsrepo "github.com/maxaixs/mandat/backend/internal/repository/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These integration tests use setupPool, which truncates the news table. They
// only run when DATABASE_URL is explicitly set by the caller; never set it here.

// seoTranslationText is a translation text with every translatable new field filled.
func seoTranslationText(title string) models.TranslationText {
	return models.TranslationText{
		Title:           title,
		Description:     "Перекладений опис",
		Text:            "<p>Перекладений текст</p>",
		MetaDescription: "Перекладений SEO-опис",
		Tags:            []string{"Технології переклад", "Космос переклад"},
		CoverCaption:    "Перекладений підпис обкладинки",
		ImageCaptions:   []string{"Перекладений підпис 1", "Перекладений підпис 2"},
	}
}

// createSeoArticle seeds an article with two images and aligned captions and authors.
func createSeoArticle(
	t *testing.T,
	repo *newsrepo.NewsRepo,
	slug string,
	status models.Status,
	publishedAt time.Time,
) *models.News {
	t.Helper()

	news := newsFixture(slug, status, publishedAt)
	news.MetaDescription = "Оригінальний SEO-опис"
	news.Tags = []string{"Технології", "Космос"}
	news.CoverCaption = "Оригінальний підпис обкладинки"
	news.CoverAuthor = "Оригінальний автор обкладинки"
	news.ImageURLs = []string{
		"https://example.com/images/seo-01.jpg",
		"https://example.com/images/seo-02.jpg",
	}
	news.ImageCaptions = []string{"Оригінальний підпис 1", "Оригінальний підпис 2"}
	news.ImageAuthors = []string{"Оригінальний автор 1", "Оригінальний автор 2"}
	require.NoError(t, repo.Create(context.Background(), news))

	return news
}

// saveSeoText saves a hand-edited translation carrying every new field.
func saveSeoText(
	t *testing.T,
	repo *newsrepo.TranslationRepo,
	newsID uuid.UUID,
	lang models.Lang,
	text models.TranslationText,
) {
	t.Helper()

	require.NoError(t, repo.SaveTranslation(context.Background(), newsID, lang, text))
}

// requireNewsBySlug finds one result by slug.
func requireNewsBySlug(t *testing.T, items []*models.News, slug string) *models.News {
	t.Helper()

	for _, item := range items {
		if item.Slug == slug {
			return item
		}
	}

	t.Fatalf("article %q is missing from the results", slug)

	return nil
}

func TestNewsRepo_SeoFields_CreateUpdateGetBySlugRoundTrip(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	news := publishedNews("seo-round-trip", time.Now().UTC().Add(-time.Hour))
	news.MetaDescription = "Початковий SEO-опис"
	news.Tags = []string{"Технології", "Космос"}
	news.CoverCaption = "Початковий підпис обкладинки"
	news.CoverAuthor = "Початковий автор обкладинки"
	news.ImageURLs = []string{
		"https://example.com/images/seo-a.jpg",
		"https://example.com/images/seo-b.jpg",
	}
	news.ImageCaptions = []string{"Перший підпис", "Другий підпис"}
	news.ImageAuthors = []string{"Перший автор", "Другий автор"}
	require.NoError(t, repo.Create(ctx, news))

	got, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, "Початковий SEO-опис", got.MetaDescription)
	assert.Equal(t, []string{"Технології", "Космос"}, got.Tags)
	assert.Equal(t, "Початковий підпис обкладинки", got.CoverCaption)
	assert.Equal(t, "Початковий автор обкладинки", got.CoverAuthor)
	assert.Equal(t, []string{"Перший підпис", "Другий підпис"}, got.ImageCaptions)
	assert.Equal(t, []string{"Перший автор", "Другий автор"}, got.ImageAuthors)

	news.MetaDescription = "Оновлений SEO-опис"
	news.Tags = []string{"Політика", "Економіка"}
	news.CoverCaption = "Оновлений підпис обкладинки"
	news.CoverAuthor = "Оновлений автор обкладинки"
	news.ImageCaptions = []string{"Оновлений підпис 1", "Оновлений підпис 2"}
	news.ImageAuthors = []string{"Оновлений автор 1", "Оновлений автор 2"}
	require.NoError(t, repo.Update(ctx, news))

	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, "Оновлений SEO-опис", got.MetaDescription)
	assert.Equal(t, []string{"Політика", "Економіка"}, got.Tags)
	assert.Equal(t, "Оновлений підпис обкладинки", got.CoverCaption)
	assert.Equal(t, "Оновлений автор обкладинки", got.CoverAuthor)
	assert.Equal(t, []string{"Оновлений підпис 1", "Оновлений підпис 2"}, got.ImageCaptions)
	assert.Equal(t, []string{"Оновлений автор 1", "Оновлений автор 2"}, got.ImageAuthors)
}

func TestNewsRepo_SeoFields_EmptySlicesReadBackNonNil(t *testing.T) {
	tests := []struct {
		name   string
		slug   string
		values []string
	}{
		{"nil", "seo-empty-nil", nil},
		{"empty", "seo-empty-slice", []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := setupRepo(t)
			ctx := context.Background()

			news := draftNews(tt.slug)
			news.Tags = tt.values
			news.ImageCaptions = tt.values
			news.ImageAuthors = tt.values
			require.NoError(t, repo.Create(ctx, news))

			got, err := repo.GetBySlug(ctx, news.Slug)
			require.NoError(t, err)
			require.NotNil(t, got.Tags, "Tags must read back as a non-nil slice")
			assert.Len(t, got.Tags, 0)
			require.NotNil(t, got.ImageCaptions, "ImageCaptions must read back as a non-nil slice")
			assert.Len(t, got.ImageCaptions, 0)
			require.NotNil(t, got.ImageAuthors, "ImageAuthors must read back as a non-nil slice")
			assert.Len(t, got.ImageAuthors, 0)
		})
	}
}

func TestNewsRepo_GetLocalizedBySlug_SeoFieldsTranslatedOrFallback(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()

	news := createSeoArticle(t, repo, "seo-localized-detail", models.StatusPublished,
		time.Now().UTC().Add(-time.Hour))
	text := seoTranslationText("Російський заголовок")
	saveSeoText(t, translations, news.ID, models.LangRU, text)

	ru, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
	require.NoError(t, err)
	assert.Equal(t, text.MetaDescription, ru.MetaDescription)
	assert.Equal(t, text.Tags, ru.Tags)
	assert.Equal(t, text.CoverCaption, ru.CoverCaption)
	assert.Equal(t, text.ImageCaptions, ru.ImageCaptions)
	assert.Equal(t, news.CoverAuthor, ru.CoverAuthor, "cover author is never translated")
	assert.Equal(t, news.ImageAuthors, ru.ImageAuthors, "image authors are never translated")

	en, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangEN)
	require.NoError(t, err)
	assert.Equal(t, news.MetaDescription, en.MetaDescription, "no done translation falls back to the original")
	assert.Equal(t, news.Tags, en.Tags)
	assert.Equal(t, news.CoverCaption, en.CoverCaption)
	assert.Equal(t, news.ImageCaptions, en.ImageCaptions)
	assert.Equal(t, news.CoverAuthor, en.CoverAuthor)
	assert.Equal(t, news.ImageAuthors, en.ImageAuthors)
}

func TestNewsRepo_ListPublished_SeoFieldsTranslatedOrFallback(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()

	news := createSeoArticle(t, repo, "seo-localized-list", models.StatusPublished,
		time.Now().UTC().Add(-time.Hour))
	text := seoTranslationText("Російський заголовок списку")
	saveSeoText(t, translations, news.ID, models.LangRU, text)

	ruItems, err := repo.ListPublished(ctx, models.ListFilter{Limit: 10, Lang: models.LangRU})
	require.NoError(t, err)
	ru := requireNewsBySlug(t, ruItems, news.Slug)
	assert.Equal(t, text.MetaDescription, ru.MetaDescription)
	assert.Equal(t, text.Tags, ru.Tags)
	assert.Equal(t, text.CoverCaption, ru.CoverCaption)
	assert.Equal(t, text.ImageCaptions, ru.ImageCaptions)
	assert.Equal(t, news.CoverAuthor, ru.CoverAuthor, "cover author is never translated")
	assert.Equal(t, news.ImageAuthors, ru.ImageAuthors, "image authors are never translated")

	enItems, err := repo.ListPublished(ctx, models.ListFilter{Limit: 10, Lang: models.LangEN})
	require.NoError(t, err)
	en := requireNewsBySlug(t, enItems, news.Slug)
	assert.Equal(t, news.MetaDescription, en.MetaDescription, "no done translation falls back to the original")
	assert.Equal(t, news.Tags, en.Tags)
	assert.Equal(t, news.CoverCaption, en.CoverCaption)
	assert.Equal(t, news.ImageCaptions, en.ImageCaptions)
	assert.Equal(t, news.CoverAuthor, en.CoverAuthor)
	assert.Equal(t, news.ImageAuthors, en.ImageAuthors)
}

func TestNewsRepo_GetLocalizedBySlug_ImageCaptionsNeedMatchingLength(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()

	news := createSeoArticle(t, repo, "seo-caption-length", models.StatusPublished,
		time.Now().UTC().Add(-time.Hour))
	text := seoTranslationText("Переклад з підписами")

	t.Run("shorter translation falls back to the original", func(t *testing.T) {
		mismatch := text
		mismatch.ImageCaptions = []string{"Лише один перекладений підпис"}
		saveSeoText(t, translations, news.ID, models.LangRU, mismatch)

		got, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
		require.NoError(t, err)
		assert.Equal(t, news.ImageCaptions, got.ImageCaptions,
			"a shorter translated caption list cannot be aligned with the images")
		assert.Equal(t, text.CoverCaption, got.CoverCaption,
			"the cover caption is a scalar and still comes from the translation")
	})

	t.Run("longer translation falls back to the original", func(t *testing.T) {
		mismatch := text
		mismatch.ImageCaptions = []string{"Раз", "Два", "Три"}
		saveSeoText(t, translations, news.ID, models.LangRU, mismatch)

		got, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
		require.NoError(t, err)
		assert.Equal(t, news.ImageCaptions, got.ImageCaptions,
			"a longer translated caption list cannot be aligned with the images")
	})

	t.Run("matching translation is used", func(t *testing.T) {
		saveSeoText(t, translations, news.ID, models.LangRU, text)

		got, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
		require.NoError(t, err)
		assert.Equal(t, text.ImageCaptions, got.ImageCaptions,
			"an aligned translated caption list replaces the original")
	})
}

func TestNewsRepo_SearchPublished_MatchesTagsExactlyIgnoringCase(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)

	tagged := publishedNews("search-tag-exact", base)
	tagged.Title = "Стаття без ключового слова в заголовку"
	tagged.Tags = []string{"Технології", "Космос"}

	substring := publishedNews("search-tag-substring", base.Add(time.Hour))
	substring.Title = "Зовсім інша стаття"
	substring.Tags = []string{"Космонавтика"}

	draft := newsFixture("search-tag-draft", models.StatusDraft, base.Add(2*time.Hour))
	draft.Title = "Чернетка без ключового слова"
	draft.Tags = []string{"Технології"}

	for _, news := range []*models.News{tagged, substring, draft} {
		require.NoError(t, repo.Create(ctx, news))
	}

	tests := []struct {
		name      string
		query     string
		wantSlugs []string
	}{
		{"exact tag ignoring case", "ТЕХНОЛОГІЇ", []string{"search-tag-exact"}},
		{"exact tag does not match a longer tag", "Космос", []string{"search-tag-exact"}},
		{"tag prefix is not a match", "Техн", []string{}},
		{"longer tag is found by its own exact value", "Космонавтика", []string{"search-tag-substring"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, err := repo.SearchPublished(ctx, tt.query, models.LangUA, 10)
			require.NoError(t, err)
			assert.Equal(t, tt.wantSlugs, searchResultSlugs(items),
				"query %q must match tags exactly, not as a substring", tt.query)
		})
	}
}

func TestNewsRepo_SearchPublished_UsesTranslatedTagsForLanguage(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()

	news := createSeoArticle(t, repo, "search-tag-translation", models.StatusPublished,
		time.Now().UTC().Add(-time.Hour))
	saveSeoText(t, translations, news.ID, models.LangRU, seoTranslationText("Перекладений заголовок пошуку"))

	tests := []struct {
		name  string
		query string
		lang  models.Lang
		want  []string
	}{
		{"translated tag", "Технології переклад", models.LangRU, []string{news.Slug}},
		{"translated tag ignoring case", "ТЕХНОЛОГІЇ ПЕРЕКЛАД", models.LangRU, []string{news.Slug}},
		{"original tag hidden by the done translation", "Технології", models.LangRU, []string{}},
		{"original tag used without a done translation", "Технології", models.LangEN, []string{news.Slug}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, err := repo.SearchPublished(ctx, tt.query, tt.lang, 10)
			require.NoError(t, err)
			assert.Equal(t, tt.want, searchResultSlugs(items))
		})
	}
}

func TestNewsRepo_Update_SeoTagsAndCaptionsRequeueAutomaticTranslation(t *testing.T) {
	tests := []struct {
		name   string
		slug   string
		change func(*models.News)
	}{
		{"tags", "seo-requeue-tags", func(n *models.News) {
			n.Tags = []string{"НовийТег"}
		}},
		{"cover caption", "seo-requeue-cover-caption", func(n *models.News) {
			n.CoverCaption = "Новий підпис обкладинки"
		}},
		{"image captions", "seo-requeue-image-captions", func(n *models.News) {
			n.ImageCaptions = []string{"Новий підпис 1", "Новий підпис 2"}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, translations, pool := setupTranslationRepo(t)
			ctx := context.Background()
			news := createSeoArticle(t, repo, tt.slug, models.StatusDraft, time.Now().UTC())

			jobs, err := translations.ClaimTranslations(ctx, 10, time.Minute)
			require.NoError(t, err)
			require.Len(t, jobs, 2)
			for _, job := range jobs {
				stored, err := translations.CompleteTranslation(ctx, job, seoTranslationText("Автоматичний переклад"))
				require.NoError(t, err)
				require.True(t, stored)
			}

			manualLang := jobs[1].To
			saveSeoText(t, translations, news.ID, manualLang, seoTranslationText("Вручну виправлений переклад"))
			autoLang := jobs[0].To

			before := translationRows(t, pool, news.ID)
			require.Equal(t, models.TranslationDone, before[autoLang].status)
			require.False(t, before[autoLang].manual)
			require.Equal(t, models.TranslationDone, before[manualLang].status)
			require.True(t, before[manualLang].manual)

			changed := *news
			tt.change(&changed)
			require.NoError(t, repo.Update(ctx, &changed))

			after := translationRows(t, pool, news.ID)
			assert.Equal(t, models.TranslationPending, after[autoLang].status,
				"changing only %s must re-queue the automatic translation", tt.name)
			assert.Zero(t, after[autoLang].attempts)
			assert.Equal(t, models.TranslationDone, after[manualLang].status,
				"a manual translation must stay done")
		})
	}
}

func TestTranslationRepo_SaveTranslationAndListTranslations_CarrySeoFields(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()
	news := createSeoArticle(t, repo, "translation-seo-round-trip", models.StatusDraft, time.Now().UTC())
	text := seoTranslationText("Перекладений заголовок")

	saveSeoText(t, translations, news.ID, models.LangRU, text)

	rows, err := translations.ListTranslations(ctx, []uuid.UUID{news.ID})
	require.NoError(t, err)
	require.Contains(t, rows, news.ID)
	require.Contains(t, rows[news.ID], models.LangRU)
	got := rows[news.ID][models.LangRU]
	require.NotNil(t, got)
	assert.Equal(t, text.MetaDescription, got.MetaDescription)
	assert.Equal(t, text.Tags, got.Tags)
	require.NotNil(t, got.Tags, "Tags must read back as a non-nil slice")
	assert.Equal(t, text.CoverCaption, got.CoverCaption)
	assert.Equal(t, text.ImageCaptions, got.ImageCaptions)
	require.NotNil(t, got.ImageCaptions, "ImageCaptions must read back as a non-nil slice")
}

func TestTranslationRepo_ClaimTranslations_SourceCarriesSeoFields(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()
	news := createSeoArticle(t, repo, "claim-seo-source", models.StatusDraft, time.Now().UTC())
	setRowDue(t, pool, news.ID, models.LangEN, time.Now().Add(time.Hour))

	jobs, err := translations.ClaimTranslations(ctx, 1, time.Minute)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	assert.Equal(t, models.LangRU, jobs[0].To)
	assert.Equal(t, news.MetaDescription, jobs[0].Source.MetaDescription)
	assert.Equal(t, news.Tags, jobs[0].Source.Tags)
	assert.Equal(t, news.CoverCaption, jobs[0].Source.CoverCaption)
	assert.Equal(t, news.ImageCaptions, jobs[0].Source.ImageCaptions)
}

func TestTranslationRepo_CompleteTranslation_StoresSeoFields(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()
	news := createSeoArticle(t, repo, "complete-seo-fields", models.StatusDraft, time.Now().UTC())

	jobs, err := translations.ClaimTranslations(ctx, 1, time.Minute)
	require.NoError(t, err)
	require.Len(t, jobs, 1)

	text := seoTranslationText("Готовий переклад")
	stored, err := translations.CompleteTranslation(ctx, jobs[0], text)
	require.NoError(t, err)
	require.True(t, stored)

	rows, err := translations.ListTranslations(ctx, []uuid.UUID{news.ID})
	require.NoError(t, err)
	require.Contains(t, rows, news.ID)
	require.Contains(t, rows[news.ID], jobs[0].To)
	got := rows[news.ID][jobs[0].To]
	require.NotNil(t, got)
	assert.Equal(t, models.TranslationDone, got.Status)
	assert.False(t, got.Manual)
	assert.Equal(t, text.MetaDescription, got.MetaDescription)
	assert.Equal(t, text.Tags, got.Tags)
	assert.Equal(t, text.CoverCaption, got.CoverCaption)
	assert.Equal(t, text.ImageCaptions, got.ImageCaptions)
}
