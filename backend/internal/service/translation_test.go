package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Fakes: the translation queue and the external translator ---

type completedCall struct {
	job  *models.TranslationJob
	text models.TranslationText
}

type retriedCall struct {
	job       *models.TranslationJob
	nextTryAt time.Time
	reason    string
}

type failedCall struct {
	job    *models.TranslationJob
	reason string
}

// translationQueueFake records every queue operation ProcessBatch performs.
type translationQueueFake struct {
	jobs     []*models.TranslationJob
	claimErr error

	claimCalls int
	claimLimit int
	claimLease time.Duration

	completeOK  bool
	completeErr error
	retryErr    error
	failErr     error

	completes []completedCall
	retries   []retriedCall
	failures  []failedCall
}

var _ TranslationQueue = (*translationQueueFake)(nil)

func newTranslationQueueFake(jobs ...*models.TranslationJob) *translationQueueFake {
	return &translationQueueFake{jobs: jobs, completeOK: true}
}

func (q *translationQueueFake) ClaimTranslations(
	_ context.Context,
	limit int,
	lease time.Duration,
) ([]*models.TranslationJob, error) {
	q.claimCalls++
	q.claimLimit = limit
	q.claimLease = lease
	if q.claimErr != nil {
		return nil, q.claimErr
	}

	return q.jobs, nil
}

func (q *translationQueueFake) CompleteTranslation(
	_ context.Context,
	job *models.TranslationJob,
	text models.TranslationText,
) (bool, error) {
	q.completes = append(q.completes, completedCall{job: job, text: text})
	if q.completeErr != nil {
		return false, q.completeErr
	}

	return q.completeOK, nil
}

func (q *translationQueueFake) RetryTranslation(
	_ context.Context,
	job *models.TranslationJob,
	nextTryAt time.Time,
	reason string,
) error {
	q.retries = append(q.retries, retriedCall{job: job, nextTryAt: nextTryAt, reason: reason})

	return q.retryErr
}

func (q *translationQueueFake) FailTranslation(
	_ context.Context,
	job *models.TranslationJob,
	reason string,
) error {
	q.failures = append(q.failures, failedCall{job: job, reason: reason})

	return q.failErr
}

type translateCall struct {
	from, to models.Lang
	in       models.TranslationText
}

// translatorFake returns a fixed result or error for every call.
// A non-empty errs slice overrides err call by call.
type translatorFake struct {
	result models.TranslationText
	err    error
	errs   []error
	calls  []translateCall
}

var _ Translator = (*translatorFake)(nil)

func (t *translatorFake) Translate(
	_ context.Context,
	from models.Lang,
	to models.Lang,
	in models.TranslationText,
) (models.TranslationText, error) {
	call := len(t.calls)
	t.calls = append(t.calls, translateCall{from: from, to: to, in: in})
	if call < len(t.errs) && t.errs[call] != nil {
		return models.TranslationText{}, t.errs[call]
	}
	if t.err != nil {
		return models.TranslationText{}, t.err
	}

	return t.result, nil
}

func translationJob(lang models.Lang, attempts int) *models.TranslationJob {
	return &models.TranslationJob{
		NewsID:     uuid.New(),
		From:       models.LangUA,
		To:         lang,
		Source:     models.TranslationText{Title: "Оригінал", Description: "Опис", Text: "Текст"},
		SourceHash: "hash-" + string(lang),
		Attempts:   attempts,
	}
}

var fixedTranslationNow = time.Date(2026, time.December, 4, 12, 0, 0, 0, time.UTC)

func newTranslationTestService(
	queue TranslationQueue,
	translator Translator,
	cfg TranslationConfig,
) *TranslationService {
	svc := NewTranslationService(queue, translator, slog.New(slog.NewTextHandler(io.Discard, nil)), cfg)
	svc.now = func() time.Time { return fixedTranslationNow }

	return svc
}

func defaultTranslationConfig() TranslationConfig {
	return TranslationConfig{PollInterval: time.Hour, Batch: 4, Lease: 5 * time.Minute}
}

// --- ProcessBatch: happy path ---

func TestTranslationService_ProcessBatch_TranslatesAndCompletesAllClaimedJobs(t *testing.T) {
	ruJob := translationJob(models.LangRU, 0)
	enJob := translationJob(models.LangEN, 0)
	queue := newTranslationQueueFake(ruJob, enJob)
	translated := models.TranslationText{Title: "Переклад", Description: "Опис", Text: "<p>Текст</p>"}
	translator := &translatorFake{result: translated}
	svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

	count, err := svc.ProcessBatch(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 2, count, "the claimed count is what the worker reports")
	require.Equal(t, 1, queue.claimCalls)
	assert.Equal(t, 4, queue.claimLimit, "the configured batch size must be claimed")
	assert.Equal(t, 5*time.Minute, queue.claimLease, "the configured lease must be claimed")
	require.Len(t, translator.calls, 2)
	assert.Equal(t, models.LangUA, translator.calls[0].from)
	assert.Equal(t, models.LangRU, translator.calls[0].to)
	assert.Equal(t, ruJob.Source, translator.calls[0].in)
	assert.Equal(t, models.LangEN, translator.calls[1].to)
	require.Len(t, queue.completes, 2)
	assert.Equal(t, ruJob, queue.completes[0].job)
	assert.Equal(t, translated, queue.completes[0].text)
	assert.Equal(t, enJob, queue.completes[1].job)
	assert.Empty(t, queue.retries)
	assert.Empty(t, queue.failures)
}

// --- ProcessBatch: failure policy ---

func TestTranslationService_ProcessBatch_RetriesUnavailableTranslator(t *testing.T) {
	tests := []struct {
		name     string
		attempts int
		wantWait time.Duration
		wantFail bool
	}{
		{"first failure", 0, translationRetryDelays[0], false},
		{"second failure", 1, translationRetryDelays[1], false},
		{"third failure", 2, translationRetryDelays[2], false},
		{"give up after third failure", 3, 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			job := translationJob(models.LangRU, tt.attempts)
			queue := newTranslationQueueFake(job)
			translator := &translatorFake{err: errors.New("service is down")}
			svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

			count, err := svc.ProcessBatch(context.Background())

			require.NoError(t, err, "a translator failure must not fail the batch")
			assert.Equal(t, 1, count)
			assert.Empty(t, queue.completes)
			if tt.wantFail {
				require.Len(t, queue.failures, 1)
				assert.Equal(t, job, queue.failures[0].job)
				assert.Equal(t, reasonTranslationUnavailable, queue.failures[0].reason)
				assert.Empty(t, queue.retries)
			} else {
				require.Len(t, queue.retries, 1)
				assert.Equal(t, job, queue.retries[0].job)
				assert.Equal(t, fixedTranslationNow.Add(tt.wantWait), queue.retries[0].nextTryAt)
				assert.Equal(t, reasonTranslationUnavailable, queue.retries[0].reason)
				assert.Empty(t, queue.failures)
			}
		})
	}
}

func TestTranslationService_ProcessBatch_FailsRejectedTranslationImmediately(t *testing.T) {
	job := translationJob(models.LangEN, 0)
	queue := newTranslationQueueFake(job)
	translator := &translatorFake{err: errs.ErrTranslationRejected}
	svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

	count, err := svc.ProcessBatch(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 1, count)
	require.Len(t, queue.failures, 1)
	assert.Equal(t, job, queue.failures[0].job)
	assert.Equal(t, reasonTranslationRejected, queue.failures[0].reason)
	assert.Empty(t, queue.retries, "a rejection must not be retried")
	assert.Empty(t, queue.completes)
}

func TestTranslationService_ProcessBatch_CapsTranslatedTabTitleToLimit(t *testing.T) {
	job := translationJob(models.LangRU, 0)
	job.Source.TabTitle = strings.Repeat("ж", MaxTabTitleLen)
	queue := newTranslationQueueFake(job)
	long := strings.Repeat("Ж", MaxTabTitleLen+1)
	translator := &translatorFake{result: models.TranslationText{
		Title:    "Переклад",
		TabTitle: "  " + long + "  ",
	}}
	svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

	count, err := svc.ProcessBatch(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 1, count)
	require.Len(t, queue.completes, 1)
	assert.Equal(t, strings.Repeat("Ж", MaxTabTitleLen), queue.completes[0].text.TabTitle,
		"a translated tab title must be capped before the store's length check")
}

func TestTranslationService_ProcessBatch_StaleResultIsDiscardedWithoutRetry(t *testing.T) {
	job := translationJob(models.LangRU, 0)
	queue := newTranslationQueueFake(job)
	queue.completeOK = false
	translator := &translatorFake{result: models.TranslationText{Title: "Старий переклад"}}
	svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

	count, err := svc.ProcessBatch(context.Background())

	require.NoError(t, err)
	assert.Equal(t, 1, count)
	require.Len(t, queue.completes, 1, "completion is attempted but the row can reject it")
	assert.Empty(t, queue.retries, "a stale result is expected, not a translator failure")
	assert.Empty(t, queue.failures)
}

func TestTranslationService_ProcessBatch_ClaimErrorIsReturned(t *testing.T) {
	cause := errors.New("queue is down")
	queue := newTranslationQueueFake()
	queue.claimErr = cause
	svc := newTranslationTestService(queue, &translatorFake{}, defaultTranslationConfig())

	count, err := svc.ProcessBatch(context.Background())

	require.Error(t, err)
	assert.True(t, errors.Is(err, cause), "the queue cause must be preserved, got %v", err)
	assert.Zero(t, count)
}

func TestTranslationService_ProcessBatch_StoreErrorsDoNotStopOtherJobs(t *testing.T) {
	first := translationJob(models.LangRU, 0)
	second := translationJob(models.LangEN, 0)
	third := translationJob(models.LangRU, 1)
	queue := newTranslationQueueFake(first, second, third)
	queue.completeErr = errors.New("write failed")
	queue.retryErr = errors.New("retry write failed")
	queue.failErr = errors.New("fail write failed")
	translator := &translatorFake{
		result: models.TranslationText{Title: "Переклад"},
		errs: []error{
			nil,
			errors.New("translator unavailable"),
			errs.ErrTranslationRejected,
		},
	}
	svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

	count, err := svc.ProcessBatch(context.Background())

	require.NoError(t, err, "a single store error must not fail the whole batch")
	assert.Equal(t, 3, count)
	require.Len(t, translator.calls, 3, "every job must still be translated")
	assert.Len(t, queue.completes, 1)
	assert.Len(t, queue.retries, 1)
	assert.Len(t, queue.failures, 1, "the rejected job must still be failed despite the store error")
}

func TestTranslationService_ProcessBatch_StoredReasonsHideTranslatorDetails(t *testing.T) {
	const secret = "sk-secret-from-provider-must-not-be-stored"
	tests := []struct {
		name        string
		translator  *translatorFake
		wantReasons func(*translationQueueFake) []string
	}{
		{
			name:       "unavailable",
			translator: &translatorFake{err: errors.New("provider answered with " + secret)},
			wantReasons: func(q *translationQueueFake) []string {
				return []string{q.retries[0].reason}
			},
		},
		{
			name:       "rejected",
			translator: &translatorFake{err: fmtWrap(errs.ErrTranslationRejected, "bad request with "+secret)},
			wantReasons: func(q *translationQueueFake) []string {
				return []string{q.failures[0].reason}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queue := newTranslationQueueFake(translationJob(models.LangRU, 0))
			svc := newTranslationTestService(queue, tt.translator, defaultTranslationConfig())

			_, err := svc.ProcessBatch(context.Background())

			require.NoError(t, err)
			for _, reason := range tt.wantReasons(queue) {
				assert.NotEmpty(t, reason)
				assert.NotContains(t, reason, secret,
					"the admin-facing reason must never carry provider details")
			}
		})
	}
}

// --- Run and Notify ---

// scriptedQueue returns one scripted batch per claim and then empty batches.
type scriptedQueue struct {
	mu      sync.Mutex
	batches [][]*models.TranslationJob
	claims  int
}

var _ TranslationQueue = (*scriptedQueue)(nil)

func (q *scriptedQueue) ClaimTranslations(
	_ context.Context,
	_ int,
	_ time.Duration,
) ([]*models.TranslationJob, error) {
	q.mu.Lock()
	defer q.mu.Unlock()

	q.claims++
	if len(q.batches) == 0 {
		return []*models.TranslationJob{}, nil
	}
	batch := q.batches[0]
	q.batches = q.batches[1:]

	return batch, nil
}

func (q *scriptedQueue) CompleteTranslation(
	_ context.Context,
	_ *models.TranslationJob,
	_ models.TranslationText,
) (bool, error) {
	return true, nil
}

func (q *scriptedQueue) RetryTranslation(_ context.Context, _ *models.TranslationJob, _ time.Time, _ string) error {
	return nil
}

func (q *scriptedQueue) FailTranslation(_ context.Context, _ *models.TranslationJob, _ string) error {
	return nil
}

func (q *scriptedQueue) claimCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()

	return q.claims
}

func TestTranslationService_Run_DrainsBatchesThenStopsOnCancel(t *testing.T) {
	batch := []*models.TranslationJob{translationJob(models.LangRU, 0), translationJob(models.LangEN, 0)}
	queue := &scriptedQueue{batches: [][]*models.TranslationJob{batch}}
	cfg := defaultTranslationConfig()
	cfg.Batch = 2
	cfg.PollInterval = 10 * time.Millisecond
	svc := newTranslationTestService(queue, &translatorFake{result: models.TranslationText{Title: "Переклад"}}, cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		svc.Run(ctx)
		close(done)
	}()

	require.Eventually(t, func() bool {
		return queue.claimCount() >= 2
	}, 2*time.Second, 5*time.Millisecond, "Run must drain a full batch and then claim again")

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop after the context was cancelled")
	}
}

func TestTranslationService_Notify_NeverBlocksWithoutRun(t *testing.T) {
	queue := &scriptedQueue{}
	svc := newTranslationTestService(queue, &translatorFake{}, defaultTranslationConfig())

	done := make(chan struct{})
	go func() {
		for range 100 {
			svc.Notify()
		}
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Notify blocked even though the worker is not running")
	}
}

// fmtWrap is a tiny helper to build a rejected error carrying provider text.
func fmtWrap(err error, detail string) error {
	return errors.Join(err, errors.New(detail))
}

// --- Rich text ---

func TestTranslationService_ProcessBatch_SanitizesTranslatedTextAndCaption(t *testing.T) {
	tests := []struct {
		name        string
		text        string
		caption     string
		wantText    string
		wantCaption string
	}{
		{
			name:        "unsafe markup and caption markup are removed",
			text:        `<h2>Раздел</h2><p onclick="x()"><em>Текст</em></p><script>alert(1)</script>`,
			caption:     "  <b>Подпись</b>  ",
			wantText:    `<h2>Раздел</h2><p><em>Текст</em></p>`,
			wantCaption: "Подпись",
		},
		{
			name:     "dropped markup becomes paragraphs",
			text:     "Первый\n\nВторой\nТретий",
			wantText: "<p>Первый</p><p>Второй<br>Третий</p>",
		},
		{
			name:        "caption is capped at 300 runes",
			text:        "<p>Текст</p>",
			caption:     strings.Repeat("ж", MaxCaptionLen+1),
			wantText:    "<p>Текст</p>",
			wantCaption: strings.Repeat("ж", MaxCaptionLen),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			job := translationJob(models.LangRU, 0)
			job.Source.VideoCaption = "Підпис"
			queue := newTranslationQueueFake(job)
			translator := &translatorFake{result: models.TranslationText{
				Title: "Перевод", Text: tt.text, VideoCaption: tt.caption,
			}}
			svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

			_, err := svc.ProcessBatch(context.Background())

			require.NoError(t, err)
			require.Len(t, translator.calls, 1)
			assert.Equal(t, "Підпис", translator.calls[0].in.VideoCaption,
				"the source caption must reach the translator")
			require.Len(t, queue.completes, 1)
			assert.Equal(t, tt.wantText, queue.completes[0].text.Text)
			assert.Equal(t, tt.wantCaption, queue.completes[0].text.VideoCaption)
		})
	}
}

func TestTranslationService_ProcessBatch_RetriesATranslationWithoutVisibleText(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{"empty paragraph", "<p></p>"},
		{"script only", "<script>x</script>"},
		{"line break only", "<p><br></p>"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queue := newTranslationQueueFake(translationJob(models.LangRU, 0))
			translator := &translatorFake{result: models.TranslationText{Title: "Перевод", Text: tt.text}}
			svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

			_, err := svc.ProcessBatch(context.Background())

			require.NoError(t, err)
			assert.Empty(t, queue.completes, "an empty body must not be stored as done")
			assert.Empty(t, queue.failures)
			require.Len(t, queue.retries, 1)
			assert.Equal(t, fixedTranslationNow.Add(time.Minute), queue.retries[0].nextTryAt)
		})
	}
}

func TestTranslationService_ProcessBatch_CompletesAnEmptyTextOfAnEmptySource(t *testing.T) {
	job := translationJob(models.LangRU, 0)
	job.Source.Text = ""
	queue := newTranslationQueueFake(job)
	translator := &translatorFake{result: models.TranslationText{Title: "Перевод"}}
	svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

	_, err := svc.ProcessBatch(context.Background())

	require.NoError(t, err)
	assert.Empty(t, queue.retries)
	require.Len(t, queue.completes, 1)
	assert.Empty(t, queue.completes[0].text.Text)
}

func TestTranslationService_ProcessBatch_StoresNoPhotoMarkers(t *testing.T) {
	queue := newTranslationQueueFake(translationJob(models.LangRU, 0))
	translator := &translatorFake{result: models.TranslationText{Title: "Перевод", Text: markedText}}
	svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

	_, err := svc.ProcessBatch(context.Background())

	require.NoError(t, err)
	require.Len(t, queue.completes, 1)
	assert.Equal(t, unmarkedText, queue.completes[0].text.Text)
}

func TestTranslationService_ProcessBatch_RetriesATranslationOfOnlyMarkers(t *testing.T) {
	tests := []struct {
		name string
		text string
	}{
		{"photo", `<figure data-photo="1"></figure>`},
		{"telegram post", telegramMarked},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queue := newTranslationQueueFake(translationJob(models.LangRU, 0))
			translator := &translatorFake{result: models.TranslationText{Title: "Перевод", Text: tt.text}}
			svc := newTranslationTestService(queue, translator, defaultTranslationConfig())

			_, err := svc.ProcessBatch(context.Background())

			require.NoError(t, err)
			assert.Empty(t, queue.completes, "a body of markers only has no text")
			assert.Len(t, queue.retries, 1)
		})
	}
}
