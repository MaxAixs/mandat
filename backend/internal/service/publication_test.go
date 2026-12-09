package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeScheduledNewsStore is a small in-file ScheduledNewsStore double: it returns
// a scripted due list and records each publication in the order it was called.
type fakeScheduledNewsStore struct {
	mu sync.Mutex

	due        []*models.News
	listErr    error
	results    map[uuid.UUID]bool
	publishErr map[uuid.UUID]error

	listCalls    int
	lastNow      time.Time
	publishedIDs []uuid.UUID
	calls        chan struct{}
}

var _ ScheduledNewsStore = (*fakeScheduledNewsStore)(nil)

// ListDue records now and returns the scripted due articles or listErr.
func (f *fakeScheduledNewsStore) ListDue(_ context.Context, now time.Time) ([]*models.News, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.listCalls++
	f.lastNow = now
	if f.listErr != nil {
		return nil, f.listErr
	}

	return f.due, nil
}

// PublishScheduled records the call and returns the scripted result or error.
func (f *fakeScheduledNewsStore) PublishScheduled(_ context.Context, news *models.News) (bool, error) {
	f.mu.Lock()
	f.publishedIDs = append(f.publishedIDs, news.ID)
	f.mu.Unlock()

	if f.calls != nil {
		select {
		case f.calls <- struct{}{}:
		default:
		}
	}
	if err := f.publishErr[news.ID]; err != nil {
		return false, err
	}
	if result, ok := f.results[news.ID]; ok {
		return result, nil
	}

	return true, nil
}

// newPublicationService builds the service with a discard logger.
func newPublicationService(store ScheduledNewsStore) *PublicationService {
	return NewPublicationService(store, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// dueArticle builds a due draft with a stable ID and a planned time.
func dueArticle(id uuid.UUID, slug string) *models.News {
	at := time.Now().UTC().Add(-time.Hour)

	return &models.News{
		ID:        id,
		Slug:      slug,
		Status:    models.StatusDraft,
		PublishAt: &at,
	}
}

func TestPublishDue_PublishesEveryDueArticleInListOrder(t *testing.T) {
	first, second, third := uuid.New(), uuid.New(), uuid.New()
	store := &fakeScheduledNewsStore{
		// The list order is deliberately not chronological: it must be kept.
		due: []*models.News{
			dueArticle(third, "third"),
			dueArticle(first, "first"),
			dueArticle(second, "second"),
		},
	}

	before := time.Now().UTC()
	err := newPublicationService(store).PublishDue(context.Background())
	after := time.Now().UTC()

	require.NoError(t, err)
	assert.Equal(t, 1, store.listCalls)
	assert.False(t, store.lastNow.Before(before), "ListDue must receive the current time")
	assert.False(t, store.lastNow.After(after), "ListDue must receive the current time")
	assert.Equal(t, []uuid.UUID{third, first, second}, store.publishedIDs,
		"every due article must be published in the order ListDue returned them")
}

func TestPublishDue_PublishErrorDoesNotStopOtherArticles(t *testing.T) {
	failed, first, second := uuid.New(), uuid.New(), uuid.New()
	store := &fakeScheduledNewsStore{
		due: []*models.News{
			dueArticle(failed, "failed"),
			dueArticle(first, "first"),
			dueArticle(second, "second"),
		},
		publishErr: map[uuid.UUID]error{failed: errors.New("publish failed")},
	}

	err := newPublicationService(store).PublishDue(context.Background())

	require.NoError(t, err, "only a ListDue failure is returned")
	assert.Equal(t, []uuid.UUID{failed, first, second}, store.publishedIDs,
		"one failed publication must not stop the remaining articles")
}

func TestPublishDue_FalseResultIsNotAnError(t *testing.T) {
	skipped, published := uuid.New(), uuid.New()
	store := &fakeScheduledNewsStore{
		due: []*models.News{
			dueArticle(skipped, "skipped"),
			dueArticle(published, "published"),
		},
		results: map[uuid.UUID]bool{skipped: false, published: true},
	}

	err := newPublicationService(store).PublishDue(context.Background())

	require.NoError(t, err, "false means the article was skipped, not that the job failed")
	assert.Equal(t, []uuid.UUID{skipped, published}, store.publishedIDs)
}

func TestPublishDue_ReturnsListDueError(t *testing.T) {
	want := errors.New("list due failed")
	store := &fakeScheduledNewsStore{listErr: want}

	err := newPublicationService(store).PublishDue(context.Background())

	require.Error(t, err)
	assert.True(t, errors.Is(err, want), "expected the ListDue error in the chain, got %v", err)
	assert.Empty(t, store.publishedIDs, "no article may be published when ListDue fails")
}

func TestPublicationService_RunPublishesImmediatelyAndOnInterval(t *testing.T) {
	const interval = 400 * time.Millisecond
	store := &fakeScheduledNewsStore{
		due:   []*models.News{dueArticle(uuid.New(), "run-due")},
		calls: make(chan struct{}, 8),
	}
	service := newPublicationService(store)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		service.Run(ctx, interval)
	}()

	select {
	case <-store.calls:
	case <-time.After(interval / 2):
		t.Fatal("Run must publish at once, before the first interval elapses")
	}
	select {
	case <-store.calls:
	case <-time.After(2 * interval):
		t.Fatal("Run must publish again after the interval")
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run must return when the context is cancelled")
	}
}

func TestPublicationService_RunReturnsOnCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	service := newPublicationService(&fakeScheduledNewsStore{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.Run(ctx, time.Hour)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run must return promptly when the context is already cancelled")
	}
}
