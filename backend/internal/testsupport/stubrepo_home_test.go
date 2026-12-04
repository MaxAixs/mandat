package testsupport

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubHomeNews builds a published article with an explicit category and flags.
func stubHomeNews(
	slug string,
	category models.Category,
	publishedAt time.Time,
	hero bool,
	mainEvent bool,
) *models.News {
	publishedAtCopy := publishedAt

	return &models.News{
		ID:          uuid.New(),
		Slug:        slug,
		Category:    category,
		Title:       slug,
		Description: "Стислий опис",
		Text:        "Повний текст",
		Status:      models.StatusPublished,
		Hero:        hero,
		MainEvent:   mainEvent,
		PublishedAt: &publishedAtCopy,
		CreatedAt:   publishedAt,
		UpdatedAt:   publishedAt,
	}
}

// stubHomeDraft builds a draft article that must never affect the home pick.
func stubHomeDraft(slug string, category models.Category, at time.Time) *models.News {
	return &models.News{
		ID:          uuid.New(),
		Slug:        slug,
		Category:    category,
		Title:       slug,
		Description: "Стислий опис",
		Text:        "Повний текст",
		Status:      models.StatusDraft,
		CreatedAt:   at,
		UpdatedAt:   at,
	}
}

func stubHomeSlugs(items []*models.News) []string {
	slugs := make([]string, 0, len(items))
	for _, item := range items {
		slugs = append(slugs, item.Slug)
	}

	return slugs
}

func seedStubRepo(items ...*models.News) *StubRepo {
	repo := NewStubRepo()
	for _, item := range items {
		repo.Items[item.ID] = item
	}

	return repo
}

func TestStubRepo_GetHero_NewestMainRule(t *testing.T) {
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		seed     []*models.News
		wantSlug string
	}{
		{
			name: "assigned hero wins over newer mains",
			seed: []*models.News{
				stubHomeNews("hero-assigned", models.CategoryAnalytics, base, true, false),
				stubHomeNews("hero-analytics-main", models.CategoryAnalytics, base.Add(time.Hour), false, true),
				stubHomeNews("hero-sport-main", models.CategoryInsides, base.Add(2*time.Hour), false, true),
			},
			wantSlug: "hero-assigned",
		},
		{
			name: "falls back to the newest main of any category",
			seed: []*models.News{
				stubHomeNews("hero-analytics-main", models.CategoryAnalytics, base, false, true),
				stubHomeNews("hero-sport-main", models.CategoryInsides, base.Add(time.Hour), false, true),
				stubHomeNews("hero-plain-newest", models.CategoryEconomics, base.Add(2*time.Hour), false, false),
			},
			wantSlug: "hero-sport-main",
		},
		{
			name: "second-newest main is not the hero when a newer main exists",
			seed: []*models.News{
				stubHomeNews("hero-economics-main", models.CategoryEconomics, base, false, true),
				stubHomeNews("hero-politics-main", models.CategoryPolitics, base.Add(time.Hour), false, true),
			},
			wantSlug: "hero-politics-main",
		},
		{
			name: "draft hero never becomes the hero",
			seed: []*models.News{
				stubHomeNews("hero-plain", models.CategoryAnalytics, base, false, false),
				func() *models.News {
					draft := stubHomeDraft("hero-draft", models.CategoryAnalytics, base.Add(time.Hour))
					draft.Hero = true

					return draft
				}(),
			},
			wantSlug: "",
		},
		{
			name: "plains without mains never become the hero",
			seed: []*models.News{
				stubHomeNews("hero-plain-old", models.CategoryAnalytics, base, false, false),
				stubHomeNews("hero-plain-new", models.CategoryInsides, base.Add(time.Hour), false, false),
			},
			wantSlug: "",
		},
		{
			name:     "no articles",
			seed:     nil,
			wantSlug: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := seedStubRepo(tt.seed...)

			got, err := repo.GetHero(context.Background(), models.LangUA)

			if tt.wantSlug == "" {
				require.Error(t, err)
				assert.True(t, errors.Is(err, errs.ErrNewsNotFound),
					"expected ErrNewsNotFound, got %v", err)

				return
			}

			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Equal(t, tt.wantSlug, got.Slug)
		})
	}
}

func TestStubRepo_ListHomeFeed_NewestMainRule(t *testing.T) {
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name string
		seed []*models.News
		want []string
	}{
		{
			name: "with hero the newest main leads and the other main is a regular card",
			seed: []*models.News{
				stubHomeNews("home-hero", models.CategoryAnalytics, base, true, false),
				stubHomeNews("home-analytics-main", models.CategoryAnalytics, base.Add(time.Hour), false, true),
				stubHomeNews("home-older-regular", models.CategoryEconomics, base.Add(2*time.Hour), false, false),
				stubHomeNews("home-sport-main", models.CategoryInsides, base.Add(3*time.Hour), false, true),
				stubHomeNews("home-newest-regular", models.CategoryEconomics, base.Add(4*time.Hour), false, false),
				stubHomeDraft("home-draft", models.CategoryAnalytics, base.Add(5*time.Hour)),
			},
			want: []string{"home-sport-main", "home-newest-regular", "home-older-regular", "home-analytics-main"},
		},
		{
			name: "without hero the newest main is excluded and the second-newest leads",
			seed: []*models.News{
				stubHomeNews("home-analytics-main", models.CategoryAnalytics, base.Add(2*time.Hour), false, true),
				stubHomeNews("home-sport-main", models.CategoryInsides, base.Add(3*time.Hour), false, true),
				stubHomeNews("home-regular", models.CategoryEconomics, base.Add(4*time.Hour), false, false),
			},
			want: []string{"home-analytics-main", "home-regular"},
		},
		{
			name: "without hero and without mains the feed is newest first",
			seed: []*models.News{
				stubHomeNews("home-older", models.CategoryAnalytics, base, false, false),
				stubHomeNews("home-sport-plain", models.CategoryInsides, base.Add(time.Hour), false, false),
				stubHomeNews("home-newest", models.CategoryEconomics, base.Add(2*time.Hour), false, false),
			},
			want: []string{"home-newest", "home-sport-plain", "home-older"},
		},
		{
			name: "hero alone leaves an empty feed",
			seed: []*models.News{
				stubHomeNews("home-hero", models.CategoryAnalytics, base, true, false),
				stubHomeDraft("home-draft", models.CategoryAnalytics, base.Add(time.Hour)),
			},
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := seedStubRepo(tt.seed...)

			items, err := repo.ListHomeFeed(context.Background(), models.ListFilter{Limit: 20})

			require.NoError(t, err)
			assert.Equal(t, tt.want, stubHomeSlugs(items))
		})
	}
}

func TestStubRepo_ListHomeFeed_PaginatesAfterOrdering(t *testing.T) {
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)
	repo := seedStubRepo(
		stubHomeNews("home-page-hero", models.CategoryAnalytics, base, true, false),
		stubHomeNews("home-page-01", models.CategoryEconomics, base.Add(time.Hour), false, false),
		stubHomeNews("home-page-02", models.CategoryAnalytics, base.Add(2*time.Hour), false, true),
		stubHomeNews("home-page-03", models.CategoryInsides, base.Add(3*time.Hour), false, true),
		stubHomeNews("home-page-04", models.CategoryEconomics, base.Add(4*time.Hour), false, false),
	)

	wantOrder := []string{"home-page-03", "home-page-04", "home-page-02", "home-page-01"}

	first, err := repo.ListHomeFeed(context.Background(), models.ListFilter{Limit: 2})
	require.NoError(t, err)
	assert.Equal(t, wantOrder[:2], stubHomeSlugs(first))

	second, err := repo.ListHomeFeed(context.Background(), models.ListFilter{Limit: 2, Offset: 2})
	require.NoError(t, err)
	assert.Equal(t, wantOrder[2:], stubHomeSlugs(second),
		"offset must apply after the hero exclusion and lead promotion")

	empty, err := repo.ListHomeFeed(context.Background(), models.ListFilter{Limit: 2, Offset: 4})
	require.NoError(t, err)
	assert.Empty(t, empty)
}
