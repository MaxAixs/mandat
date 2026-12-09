package service

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/maxaixs/mandat/backend/internal/models"
)

// ScheduledNewsStore reads and publishes scheduled drafts.
// The service owns this contract; internal/repository/postgres implements it.
type ScheduledNewsStore interface {
	// ListDue returns the drafts planned for now or earlier, earliest first.
	ListDue(ctx context.Context, now time.Time) ([]*models.News, error)
	// PublishScheduled reports false when the article changed after it was read.
	PublishScheduled(ctx context.Context, news *models.News) (bool, error)
}

// PublicationService publishes scheduled articles when their time comes.
type PublicationService struct {
	store  ScheduledNewsStore
	logger *slog.Logger
}

// NewPublicationService creates a PublicationService; Run starts its loop.
func NewPublicationService(store ScheduledNewsStore, logger *slog.Logger) *PublicationService {
	return &PublicationService{store: store, logger: logger}
}

// Run publishes the due articles at once, then every interval until ctx is done.
func (s *PublicationService) Run(ctx context.Context, interval time.Duration) {
	const fc = "publicationService_Run"

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if err := s.PublishDue(ctx); err != nil && ctx.Err() == nil {
			s.logger.ErrorContext(ctx, "failed to list scheduled news", "fc", fc, "error", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// PublishDue publishes every article whose time has come. A failed article is logged and
// tried again on the next call; only a failure to list them is returned.
func (s *PublicationService) PublishDue(ctx context.Context) error {
	const fc = "publicationService_PublishDue"

	due, err := s.store.ListDue(ctx, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}

	for _, news := range due {
		published, err := s.store.PublishScheduled(ctx, news)
		if err != nil {
			s.logger.ErrorContext(ctx, "failed to publish scheduled news", "fc", fc, "slug", news.Slug, "error", err)

			continue
		}
		if published {
			s.logger.InfoContext(ctx, "scheduled news published", "fc", fc, "slug", news.Slug)
		}
	}

	return nil
}
