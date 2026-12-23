package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/richtext"
)

// Admin-facing failure reasons stored with a translation; they never carry provider details.
const (
	reasonTranslationRejected    = "Сервіс перекладу відхилив запит"
	reasonTranslationUnavailable = "Сервіс перекладу недоступний"
)

// translationRetryDelays are the waits after the 1st, 2nd and 3rd failed try;
// the next failure gives the translation up as failed.
var translationRetryDelays = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute}

// TranslationQueue is the background queue of pending translations.
// The service owns this contract; internal/repository/postgres implements it.
type TranslationQueue interface {
	ClaimTranslations(ctx context.Context, limit int, lease time.Duration) ([]*models.TranslationJob, error)
	CompleteTranslation(ctx context.Context, job *models.TranslationJob, text models.TranslationText) (bool, error)
	RetryTranslation(ctx context.Context, job *models.TranslationJob, nextTryAt time.Time, reason string) error
	FailTranslation(ctx context.Context, job *models.TranslationJob, reason string) error
}

// Translator translates the article text from one site language into another.
// A refusal that retrying cannot fix wraps errs.ErrTranslationRejected.
// The service owns this contract; pkg/translator implements it.
type Translator interface {
	Translate(ctx context.Context, from models.Lang, to models.Lang, in models.TranslationText) (models.TranslationText, error)
}

// TranslationConfig tunes the background translation loop.
type TranslationConfig struct {
	// PollInterval is how often the queue is checked without a save signal.
	PollInterval time.Duration `mapstructure:"poll_interval"`
	// Batch is the most translations claimed at once.
	Batch int `mapstructure:"batch"`
	// Lease is how long a claimed translation stays hidden from other workers.
	Lease time.Duration `mapstructure:"lease"`
}

// TranslationService translates pending article translations in the background.
type TranslationService struct {
	queue      TranslationQueue
	translator Translator
	logger     *slog.Logger
	cfg        TranslationConfig
	now        func() time.Time
	wake       chan struct{}
}

// NewTranslationService creates a TranslationService; Run starts its loop.
func NewTranslationService(
	queue TranslationQueue,
	translator Translator,
	logger *slog.Logger,
	cfg TranslationConfig,
) *TranslationService {
	return &TranslationService{
		queue:      queue,
		translator: translator,
		logger:     logger,
		cfg:        cfg,
		now:        time.Now,
		wake:       make(chan struct{}, 1),
	}
}

// Run processes the queue every PollInterval and on Notify until ctx is done.
// Each wake-up drains the due translations batch by batch.
func (s *TranslationService) Run(ctx context.Context) {
	const fc = "translationService_Run"

	ticker := time.NewTicker(s.cfg.PollInterval)
	defer ticker.Stop()

	for {
		for ctx.Err() == nil {
			claimed, err := s.ProcessBatch(ctx)
			if err != nil {
				s.logger.ErrorContext(ctx, "failed to claim pending translations", "fc", fc, "error", err)

				break
			}
			if claimed < s.cfg.Batch {
				break
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

// Notify wakes the loop without blocking; signals sent while it is busy collapse into one.
func (s *TranslationService) Notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// ProcessBatch claims one batch and translates it, returning how many translations it claimed.
// A failed translation is retried later or given up; only a queue failure is returned.
func (s *TranslationService) ProcessBatch(ctx context.Context) (int, error) {
	const fc = "translationService_ProcessBatch"

	jobs, err := s.queue.ClaimTranslations(ctx, s.cfg.Batch, s.cfg.Lease)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", fc, err)
	}

	for _, job := range jobs {
		if ctx.Err() != nil {
			break
		}
		s.translateOne(ctx, job)
	}

	return len(jobs), nil
}

// translateOne translates one claimed job and records the outcome; failures are logged.
func (s *TranslationService) translateOne(ctx context.Context, job *models.TranslationJob) {
	const fc = "translationService_translateOne"

	log := s.logger.With("fc", fc, "news_id", job.NewsID, "lang", job.To)

	text, err := s.translator.Translate(ctx, job.From, job.To, job.Source)
	// The translator rejects an empty text itself; markup without any text shows only here.
	translated := text.Text
	text.Text = richtext.StripMarkers(richtext.SanitizeHTML(translated))
	if translated != "" && text.Text == "" && richtext.VisibleText(job.Source.Text) != "" {
		err = errors.New("the translated markup has no text")
	}
	if err == nil {
		text.TabTitle = capRunes(text.TabTitle, MaxTabTitleLen)
		text.VideoCaption = capRunes(richtext.VisibleText(text.VideoCaption), MaxCaptionLen)
		stored, err := s.queue.CompleteTranslation(ctx, job, text)
		if err != nil {
			log.ErrorContext(ctx, "failed to store translation", "error", err)
		} else if !stored {
			log.InfoContext(ctx, "translation discarded: the original changed meanwhile")
		}

		return
	}

	switch {
	case errors.Is(err, errs.ErrTranslationRejected):
		log.ErrorContext(ctx, "translation rejected", "error", err)
		err = s.queue.FailTranslation(ctx, job, reasonTranslationRejected)
	case job.Attempts >= len(translationRetryDelays):
		log.ErrorContext(ctx, "translation failed, giving up", "attempts", job.Attempts+1, "error", err)
		err = s.queue.FailTranslation(ctx, job, reasonTranslationUnavailable)
	default:
		log.WarnContext(ctx, "translation failed, will retry", "attempts", job.Attempts+1, "error", err)
		nextTryAt := s.now().Add(translationRetryDelays[job.Attempts])
		err = s.queue.RetryTranslation(ctx, job, nextTryAt, reasonTranslationUnavailable)
	}
	if err != nil {
		log.ErrorContext(ctx, "failed to record translation failure", "error", err)
	}
}

// capRunes trims a translated text and caps it at limit runes, so a valid original cannot
// make the translation store reject the result forever.
func capRunes(value string, limit int) string {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) <= limit {
		return value
	}

	return strings.TrimSpace(string([]rune(value)[:limit]))
}
