package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	newsrepo "github.com/maxaixs/mandat/backend/internal/repository/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Image archive: stored covers and photos with their article ---

const archiveBase = "https://cdn.example.com/"

// archiveArticle builds a draft with a cover and photos, created at createdAt.
func archiveArticle(slug string, createdAt time.Time, cover string, images ...[3]string) *models.News {
	news := draftNews(slug)
	news.Title = "Новина " + slug
	news.CreatedAt, news.UpdatedAt = createdAt, createdAt
	news.Media.Cover.URL = cover
	news.Media.Cover.Caption = "Обкладинка " + slug
	news.Media.Cover.Author = "Фотограф " + slug
	for _, image := range images {
		news.Media.Images = append(news.Media.Images, models.Photo{URL: image[0], Caption: image[1], Author: image[2]})
	}

	return news
}

func archiveURLs(images []*models.ArchiveImage) []string {
	urls := make([]string, 0, len(images))
	for _, image := range images {
		urls = append(urls, image.URL)
	}

	return urls
}

func TestArchiveRepo_ListArchiveImages(t *testing.T) {
	pool := setupPool(t)
	repo, archive := newsrepo.NewNewsRepo(pool), newsrepo.NewArchiveRepo(pool)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	require.NoError(t, repo.Create(ctx, archiveArticle("stara", now.Add(-time.Hour), archiveBase+"covers/stara.webp")))
	require.NoError(t, repo.Create(ctx, archiveArticle("nova", now, archiveBase+"covers/nova.webp",
		[3]string{archiveBase + "images/nova-1.webp", "Кіт на даху", "Олена"},
		[3]string{"https://elsewhere.example/photo.jpg", "Чуже", ""},
		[3]string{archiveBase + "images/nova-2.webp", "", ""},
	)))
	require.NoError(t, repo.Create(ctx, archiveArticle("bez-oblozhky", now.Add(-2*time.Hour), "")))

	t.Run("newest article first, cover before photos, only storage URLs", func(t *testing.T) {
		images, err := archive.ListArchiveImages(ctx, []string{archiveBase}, "", 10, 0)

		require.NoError(t, err)
		assert.Equal(t, []string{
			archiveBase + "covers/nova.webp",
			archiveBase + "images/nova-1.webp",
			archiveBase + "images/nova-2.webp",
			archiveBase + "covers/stara.webp",
		}, archiveURLs(images))
		assert.Equal(t, models.ArchiveKindCover, images[0].Kind)
		assert.Equal(t, "Обкладинка nova", images[0].Caption)
		assert.Equal(t, "Фотограф nova", images[0].Author)
		assert.Equal(t, models.ArchiveKindImage, images[1].Kind)
		assert.Equal(t, "Кіт на даху", images[1].Caption)
		assert.Equal(t, "Олена", images[1].Author)
		assert.Equal(t, "nova", images[1].NewsSlug)
		assert.Equal(t, "Новина nova", images[1].NewsTitle)
		assert.True(t, now.Equal(images[1].NewsCreatedAt), "got %v", images[1].NewsCreatedAt)
	})

	t.Run("pages", func(t *testing.T) {
		images, err := archive.ListArchiveImages(ctx, []string{archiveBase}, "", 2, 2)

		require.NoError(t, err)
		assert.Equal(t, []string{archiveBase + "images/nova-2.webp", archiveBase + "covers/stara.webp"}, archiveURLs(images))
	})

	t.Run("search by caption, author and title, case-insensitive", func(t *testing.T) {
		for query, want := range map[string][]string{
			"кІт":          {archiveBase + "images/nova-1.webp"},
			"олена":        {archiveBase + "images/nova-1.webp"},
			"новина stara": {archiveBase + "covers/stara.webp"},
			"100%":         {},
		} {
			images, err := archive.ListArchiveImages(ctx, []string{archiveBase}, query, 10, 0)

			require.NoError(t, err, query)
			assert.Equal(t, want, archiveURLs(images), query)
		}
	})
}

// --- Photos added to the image archive ---

// uploadsBase differs from archiveBase, so rows left here never show up in the other archive tests.
const uploadsBase = "https://uploads.example.com/"

func setupArchiveUploadRepo(t *testing.T) (*newsrepo.NewsRepo, *newsrepo.ArchiveRepo) {
	t.Helper()
	pool := setupPool(t)
	_, err := pool.Exec(context.Background(), "TRUNCATE archive_images")
	require.NoError(t, err)

	return newsrepo.NewNewsRepo(pool), newsrepo.NewArchiveRepo(pool)
}

func TestArchiveRepo_AddArchiveImage_ListedWithArticlePhotos(t *testing.T) {
	repo, archive := setupArchiveUploadRepo(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	require.NoError(t, repo.Create(ctx, archiveArticle("stara", now.Add(-time.Hour), uploadsBase+"covers/stara.webp")))
	require.NoError(t, repo.Create(ctx, archiveArticle("nova", now.Add(time.Hour), uploadsBase+"covers/nova.webp")))
	first := &models.ArchiveImage{URL: uploadsBase + "archive/first.webp", Caption: "Кіт на даху", Author: "Олена"}
	second := &models.ArchiveImage{URL: uploadsBase + "archive/second.webp"}
	foreign := &models.ArchiveImage{URL: "https://elsewhere.example/archive/x.webp", Caption: "Кіт", Author: "Олена"}
	for _, image := range []*models.ArchiveImage{first, second, foreign} {
		require.NoError(t, archive.AddArchiveImage(ctx, image))
		assert.WithinDuration(t, now, image.NewsCreatedAt, time.Minute)
	}

	tests := []struct {
		name   string
		query  string
		limit  int
		offset int
		want   []string
	}{
		{name: "merged newest first, own prefix only", limit: 10, want: []string{
			uploadsBase + "covers/nova.webp", second.URL, first.URL, uploadsBase + "covers/stara.webp",
		}},
		{name: "page across both", limit: 2, offset: 1, want: []string{second.URL, first.URL}},
		{name: "last page", limit: 2, offset: 3, want: []string{uploadsBase + "covers/stara.webp"}},
		{name: "search by caption", query: "кІт", limit: 10, want: []string{first.URL}},
		{name: "search by author", query: "олена", limit: 10, want: []string{first.URL}},
		{name: "wildcard is literal", query: "100%", limit: 10, want: []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			images, err := archive.ListArchiveImages(ctx, []string{uploadsBase}, tt.query, tt.limit, tt.offset)

			require.NoError(t, err)
			assert.Equal(t, tt.want, archiveURLs(images))
		})
	}

	images, err := archive.ListArchiveImages(ctx, []string{uploadsBase}, "кіт", 1, 0)
	require.NoError(t, err)
	require.Len(t, images, 1)
	assert.Equal(t, models.ArchiveKindUpload, images[0].Kind)
	assert.Equal(t, "Кіт на даху", images[0].Caption)
	assert.Equal(t, "Олена", images[0].Author)
	assert.Empty(t, images[0].NewsSlug)
	assert.Empty(t, images[0].NewsTitle)
	assert.True(t, first.NewsCreatedAt.Equal(images[0].NewsCreatedAt), "got %v", images[0].NewsCreatedAt)
}

// --- Deleting photos added to the image archive ---

func TestArchiveRepo_DeleteArchiveImage(t *testing.T) {
	repo, archive := setupArchiveUploadRepo(t)
	ctx := context.Background()
	cover, photo := uploadsBase+"covers/nova.webp", uploadsBase+"images/nova-1.webp"
	require.NoError(t, repo.Create(ctx, archiveArticle("nova", time.Now().UTC().Add(-time.Hour), cover,
		[3]string{photo, "Кіт на даху", "Олена"})))
	first := &models.ArchiveImage{URL: uploadsBase + "archive/first.webp"}
	second := &models.ArchiveImage{URL: uploadsBase + "archive/second.webp"}
	for _, image := range []*models.ArchiveImage{first, second} {
		require.NoError(t, archive.AddArchiveImage(ctx, image))
	}

	require.NoError(t, archive.DeleteArchiveImage(ctx, first.URL))

	tests := []struct {
		name string
		url  string
	}{
		{name: "already deleted", url: first.URL},
		{name: "only a part of the url", url: uploadsBase + "archive/second"},
		{name: "a wildcard is literal", url: uploadsBase + "archive/%"},
		{name: "article cover", url: cover},
		{name: "article photo", url: photo},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorIs(t, archive.DeleteArchiveImage(ctx, tt.url), errs.ErrArchiveImageNotFound)
		})
	}

	images, err := archive.ListArchiveImages(ctx, []string{uploadsBase}, "", 10, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{second.URL, cover, photo}, archiveURLs(images))
}
