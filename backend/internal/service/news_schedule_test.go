package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newScheduleTestService builds a NewsService over the shared in-memory repo,
// matching the construction used by the neighbouring service tests.
func newScheduleTestService() (*NewsService, *testsupport.StubRepo) {
	repo := testsupport.NewStubRepo()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	return NewNewsService(repo, logger, nil, nil, "", nil, nil, nil), repo
}

// scheduledInput is a valid article with the given planned publication time.
func scheduledInput(at *time.Time) NewsInput {
	return NewsInput{
		Category:  models.CategoryAnalytics,
		Title:     "Запланована стаття",
		Text:      "Повний текст",
		PublishAt: at,
	}
}

// requireValidationField pins that an error is a field-scoped validation error.
func requireValidationField(t *testing.T, err error, field string) {
	t.Helper()

	require.Error(t, err)
	var validationErr *errs.ValidationError
	require.True(t, errors.As(err, &validationErr),
		"expected *errs.ValidationError for %q, got %v", field, err)
	assert.Equal(t, field, validationErr.Field)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput))
}

func TestCreate_ScheduledArticleStaysDraftWithPublishAt(t *testing.T) {
	ctx := context.Background()
	svc, repo := newScheduleTestService()
	planned := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)

	created, err := svc.Create(ctx, scheduledInput(&planned))

	require.NoError(t, err)
	assert.Equal(t, models.StatusDraft, created.Status)
	require.NotNil(t, created.PublishAt)
	assert.True(t, created.PublishAt.Equal(planned))
	assert.Nil(t, created.PublishedAt, "a scheduled article is not published yet")

	stored, err := repo.GetBySlug(ctx, created.Slug)
	require.NoError(t, err)
	assert.Equal(t, models.StatusDraft, stored.Status)
	require.NotNil(t, stored.PublishAt)
	assert.True(t, stored.PublishAt.Equal(planned))
	assert.Nil(t, stored.PublishedAt)
}

func TestCreate_ScheduleValidation(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(*NewsInput)
		wantField string
	}{
		{
			name: "published status cannot be scheduled",
			mutate: func(in *NewsInput) {
				in.Status = models.StatusPublished
			},
			wantField: "publish_at",
		},
		{
			name: "past time cannot be scheduled",
			mutate: func(in *NewsInput) {
				past := time.Now().UTC().Add(-time.Hour)
				in.PublishAt = &past
			},
			wantField: "publish_at",
		},
		{
			name: "scheduled article still needs text",
			mutate: func(in *NewsInput) {
				in.Text = ""
			},
			wantField: "text",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			svc, _ := newScheduleTestService()
			planned := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
			input := scheduledInput(&planned)
			tt.mutate(&input)

			_, err := svc.Create(ctx, input)

			requireValidationField(t, err, tt.wantField)
		})
	}
}

func TestUpdate_SchedulingPublishedArticleRejected(t *testing.T) {
	ctx := context.Background()
	svc, repo := newScheduleTestService()
	create := scheduledInput(nil)
	create.Status = models.StatusPublished
	created, err := svc.Create(ctx, create)
	require.NoError(t, err)

	planned := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	_, err = svc.Update(ctx, created.Slug, scheduledInput(&planned))

	requireValidationField(t, err, "publish_at")
	stored, err := repo.GetBySlug(ctx, created.Slug)
	require.NoError(t, err)
	assert.Nil(t, stored.PublishAt, "a rejected schedule must not change the article")
}

func TestUpdate_MovesScheduledTime(t *testing.T) {
	ctx := context.Background()
	svc, repo := newScheduleTestService()
	first := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	created, err := svc.Create(ctx, scheduledInput(&first))
	require.NoError(t, err)

	second := first.Add(24 * time.Hour)
	updated, err := svc.Update(ctx, created.Slug, scheduledInput(&second))

	require.NoError(t, err)
	assert.Equal(t, models.StatusDraft, updated.Status)
	require.NotNil(t, updated.PublishAt)
	assert.True(t, updated.PublishAt.Equal(second), "update must move the planned time")
	assert.Nil(t, updated.PublishedAt)

	stored, err := repo.GetBySlug(ctx, created.Slug)
	require.NoError(t, err)
	require.NotNil(t, stored.PublishAt)
	assert.True(t, stored.PublishAt.Equal(second))
	assert.Nil(t, stored.PublishedAt)
}

func TestUpdate_NilPublishAtDropsScheduleAndStaysDraft(t *testing.T) {
	ctx := context.Background()
	svc, repo := newScheduleTestService()
	planned := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	created, err := svc.Create(ctx, scheduledInput(&planned))
	require.NoError(t, err)

	updated, err := svc.Update(ctx, created.Slug, scheduledInput(nil))

	require.NoError(t, err)
	assert.Equal(t, models.StatusDraft, updated.Status)
	assert.Nil(t, updated.PublishAt, "PUT without publish_at removes the schedule")
	assert.Nil(t, updated.PublishedAt)

	stored, err := repo.GetBySlug(ctx, created.Slug)
	require.NoError(t, err)
	assert.Equal(t, models.StatusDraft, stored.Status)
	assert.Nil(t, stored.PublishAt)
	assert.Nil(t, stored.PublishedAt)
}

func TestUpdate_PublishedStatusWithNilPublishAtPublishesAtOnce(t *testing.T) {
	ctx := context.Background()
	svc, repo := newScheduleTestService()
	planned := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	created, err := svc.Create(ctx, scheduledInput(&planned))
	require.NoError(t, err)

	input := scheduledInput(nil)
	input.Status = models.StatusPublished
	updated, err := svc.Update(ctx, created.Slug, input)

	require.NoError(t, err)
	assert.Equal(t, models.StatusPublished, updated.Status)
	assert.Nil(t, updated.PublishAt)
	require.NotNil(t, updated.PublishedAt, "publishing now must set published_at")
	assert.WithinDuration(t, time.Now(), *updated.PublishedAt, time.Minute)

	stored, err := repo.GetBySlug(ctx, created.Slug)
	require.NoError(t, err)
	assert.Equal(t, models.StatusPublished, stored.Status)
	assert.Nil(t, stored.PublishAt)
	require.NotNil(t, stored.PublishedAt)
	assert.True(t, stored.PublishedAt.Equal(*updated.PublishedAt))
}
