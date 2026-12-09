package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Scheduled-publication queries against PostgreSQL. These tests only run when
// DATABASE_URL is set; setupRepo skips otherwise.

// scheduledDraft builds a draft with a planned publication time.
func scheduledDraft(slug string, planned time.Time) *models.News {
	news := newsFixture(slug, models.StatusDraft, planned.Add(-time.Hour))
	news.PublishAt = &planned

	return news
}

// scheduledSlugs collects article slugs in returned order.
func scheduledSlugs(items []*models.News) []string {
	slugs := make([]string, 0, len(items))
	for _, item := range items {
		slugs = append(slugs, item.Slug)
	}

	return slugs
}

// requirePublishAtEqual pins the stored planned time.
func requirePublishAtEqual(t *testing.T, news *models.News, want time.Time) {
	t.Helper()

	require.NotNil(t, news.PublishAt)
	assert.True(t, news.PublishAt.Equal(want),
		"publish_at %v, want %v", news.PublishAt, want)
}

func TestNewsRepo_ScheduleRoundTrip(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	planned := time.Date(2027, time.January, 15, 7, 0, 0, 0, time.UTC)

	news := scheduledDraft("schedule-round-trip", planned)
	require.NoError(t, repo.Create(ctx, news))

	got, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, models.StatusDraft, got.Status)
	requirePublishAtEqual(t, got, planned)
	assert.Nil(t, got.PublishedAt)

	news.Title = "Оновлений заголовок"
	require.NoError(t, repo.Update(ctx, news))

	got, err = repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.Equal(t, "Оновлений заголовок", got.Title)
	assert.Equal(t, models.StatusDraft, got.Status)
	requirePublishAtEqual(t, got, planned)
	assert.Nil(t, got.PublishedAt)
}

func TestNewsRepo_ListDueOnlyDraftsWithPastPublishAtEarliestFirst(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	now := time.Date(2026, time.December, 7, 12, 0, 0, 0, time.UTC)

	earliest := scheduledDraft("due-earliest", now.Add(-2*time.Hour))
	later := scheduledDraft("due-later", now.Add(-time.Hour))
	future := scheduledDraft("due-future", now.Add(time.Hour))
	plain := draftNews("due-plain")
	published := publishedNews("due-published", now.Add(-3*time.Hour))

	// Inserted out of time order: ordering must come from publish_at.
	for _, news := range []*models.News{later, plain, published, earliest, future} {
		require.NoError(t, repo.Create(ctx, news), "seed %s", news.Slug)
	}

	due, err := repo.ListDue(ctx, now)
	require.NoError(t, err)
	assert.Equal(t, []string{"due-earliest", "due-later"}, scheduledSlugs(due),
		"only due drafts may be listed, earliest planned time first")

	none, err := repo.ListDue(ctx, now.Add(-3*time.Hour))
	require.NoError(t, err)
	assert.Empty(t, none, "nothing is due before its planned time")
}

func TestNewsRepo_PublishScheduledUsesPlannedTimeAndClearsSchedule(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	planned := time.Date(2026, time.December, 7, 7, 0, 0, 0, time.UTC)
	now := planned.Add(2 * time.Hour)

	news := scheduledDraft("publish-scheduled-planned", planned)
	require.NoError(t, repo.Create(ctx, news))

	due, err := repo.ListDue(ctx, now)
	require.NoError(t, err)
	require.Len(t, due, 1)

	ok, err := repo.PublishScheduled(ctx, due[0])
	require.NoError(t, err)
	require.True(t, ok, "a fresh due draft must be published")

	got, err := repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.Equal(t, models.StatusPublished, got.Status)
	require.NotNil(t, got.PublishedAt)
	assert.True(t, got.PublishedAt.Equal(planned),
		"published_at must be the planned time even when publishing is late")
	assert.Nil(t, got.PublishAt)

	remaining, err := repo.ListDue(ctx, now)
	require.NoError(t, err)
	assert.Empty(t, remaining, "a published article is no longer due")
}

func TestNewsRepo_ScheduledFlagsTakeEffectOnlyOnPublication(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	planned := time.Date(2026, time.December, 7, 7, 0, 0, 0, time.UTC)

	holder := publishedNews("scheduled-holder", planned.Add(-time.Hour))
	holder.MainEvent = true
	holder.Hero = true
	require.NoError(t, repo.Create(ctx, holder))

	scheduled := scheduledDraft("scheduled-with-flags", planned)
	scheduled.MainEvent = true
	scheduled.Hero = true
	require.NoError(t, repo.Create(ctx, scheduled))

	requireSinglePublishedMainEvent(t, repo, holder.ID)
	requireSinglePublishedHero(t, repo, holder.ID)

	got, err := repo.GetByID(ctx, scheduled.ID)
	require.NoError(t, err)
	requirePublishAtEqual(t, got, planned)
	assert.True(t, got.MainEvent, "a scheduled draft keeps its main_event flag")
	assert.True(t, got.Hero, "a scheduled draft keeps its hero flag")

	due, err := repo.ListDue(ctx, planned.Add(time.Hour))
	require.NoError(t, err)
	require.Len(t, due, 1)

	ok, err := repo.PublishScheduled(ctx, due[0])
	require.NoError(t, err)
	require.True(t, ok)

	requireSinglePublishedMainEvent(t, repo, scheduled.ID)
	requireSinglePublishedHero(t, repo, scheduled.ID)

	oldHolder, err := repo.GetByID(ctx, holder.ID)
	require.NoError(t, err)
	assert.False(t, oldHolder.MainEvent, "publication must clear the previous main event")
	assert.False(t, oldHolder.Hero, "publication must clear the previous hero")
}

func TestNewsRepo_PublishScheduledStaleSnapshotChangesNothing(t *testing.T) {
	tests := []struct {
		name    string
		deleted bool
	}{
		{name: "article edited after it was read"},
		{name: "article deleted after it was read", deleted: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := setupRepo(t)
			ctx := context.Background()
			planned := time.Date(2026, time.December, 7, 7, 0, 0, 0, time.UTC)

			holder := publishedNews("stale-holder", planned.Add(-time.Hour))
			holder.MainEvent = true
			holder.Hero = true
			require.NoError(t, repo.Create(ctx, holder))

			scheduled := scheduledDraft("stale-scheduled", planned)
			scheduled.MainEvent = true
			scheduled.Hero = true
			require.NoError(t, repo.Create(ctx, scheduled))

			due, err := repo.ListDue(ctx, planned.Add(time.Hour))
			require.NoError(t, err)
			require.Len(t, due, 1)
			snapshot := due[0]

			if tt.deleted {
				require.NoError(t, repo.Delete(ctx, snapshot.ID))
			} else {
				edited := *snapshot
				edited.Title = "Відредаговано після читання"
				edited.UpdatedAt = snapshot.UpdatedAt.Add(time.Hour)
				require.NoError(t, repo.Update(ctx, &edited))
			}

			ok, err := repo.PublishScheduled(ctx, snapshot)

			require.NoError(t, err)
			assert.False(t, ok, "a stale snapshot must not be published")
			requireSinglePublishedMainEvent(t, repo, holder.ID)
			requireSinglePublishedHero(t, repo, holder.ID)

			oldHolder, err := repo.GetByID(ctx, holder.ID)
			require.NoError(t, err)
			assert.True(t, oldHolder.MainEvent, "a stale publication must not clear the current main event")
			assert.True(t, oldHolder.Hero, "a stale publication must not clear the current hero")

			if tt.deleted {
				_, err := repo.GetByID(ctx, snapshot.ID)
				assert.True(t, errors.Is(err, errs.ErrNewsNotFound),
					"a deleted article must stay deleted, got %v", err)

				return
			}

			got, err := repo.GetByID(ctx, snapshot.ID)
			require.NoError(t, err)
			assert.Equal(t, models.StatusDraft, got.Status)
			assert.Nil(t, got.PublishedAt)
			requirePublishAtEqual(t, got, planned)
			assert.True(t, got.MainEvent, "the edited article must keep its main_event flag")
			assert.True(t, got.Hero, "the edited article must keep its hero flag")
		})
	}
}

func TestNewsRepo_ScheduledArticleHiddenFromPublicQueries(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.December, 7, 12, 0, 0, 0, time.UTC)

	scheduled := scheduledDraft("hidden-scheduled", base.Add(time.Hour))
	scheduled.Title = "Запланований заголовок"
	scheduled.MainEvent = true
	scheduled.Hero = true
	require.NoError(t, repo.Create(ctx, scheduled))

	holder := publishedNews("hidden-published-hero", base.Add(-time.Hour))
	holder.Hero = true
	require.NoError(t, repo.Create(ctx, holder))

	published, err := repo.ListPublished(ctx, models.ListFilter{Limit: 100})
	require.NoError(t, err)
	assert.NotContains(t, scheduledSlugs(published), scheduled.Slug,
		"a scheduled draft must be absent from the published list")

	found, err := repo.SearchPublished(ctx, "Запланований", models.LangUA, 10)
	require.NoError(t, err)
	assert.NotContains(t, scheduledSlugs(found), scheduled.Slug,
		"a scheduled draft must be absent from published search")

	hero, err := repo.GetHero(ctx, models.LangUA)
	require.NoError(t, err)
	require.NotNil(t, hero)
	assert.NotEqual(t, scheduled.ID, hero.ID,
		"a scheduled hero must not displace the current one before publication")

	feed, err := repo.ListHomeFeed(ctx, models.ListFilter{Limit: 100})
	require.NoError(t, err)
	assert.NotContains(t, scheduledSlugs(feed), scheduled.Slug,
		"a scheduled draft must be absent from the home feed")
}
