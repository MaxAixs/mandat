package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/image/imgconverter"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Shared fakes and helpers: stub repo, storage/media/fetcher fakes, log capture, input builders ---
// Helpers and fakes shared by the tests below; no behavior is asserted here.

// captureHandler records slog records for assertions.
type captureHandler struct {
	records []slog.Record
	attrs   []slog.Attr
}

func (h *captureHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *captureHandler) Handle(_ context.Context, r slog.Record) error {
	h.records = append(h.records, r)
	return nil
}

func (h *captureHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.attrs = append(h.attrs, attrs...)
	return h
}

func (h *captureHandler) WithGroup(string) slog.Handler { return h }

func (h *captureHandler) hasFC(fc string) bool {
	for _, r := range h.records {
		if r.Message == fc {
			return true
		}
		found := false
		r.Attrs(func(a slog.Attr) bool {
			if a.Value.String() == fc {
				found = true
			}
			return !found
		})
		if found {
			return true
		}
		for _, a := range h.attrs {
			if a.Value.String() == fc {
				return true
			}
		}
	}
	return false
}

func newTestService() (*NewsService, *testsupport.StubRepo) {
	repo := testsupport.NewStubRepo()
	handler := &captureHandler{}
	logger := slog.New(handler)
	return NewNewsService(repo, logger, nil, nil, "", nil, nil, nil, nil), repo
}

func validInput() NewsInput {
	return NewsInput{
		Category: models.CategoryAnalytics,
		Title:    "Уряд схвалив новий бюджет",
		Text:     "Повний текст статті",
		// Publishing needs an SEO description.
		MetaDescription: "Уряд схвалив бюджет: головне",
	}
}

func publishedMainEventItems(repo *testsupport.StubRepo) []*models.News {
	var items []*models.News
	for _, item := range repo.Items {
		if item.Status == models.StatusPublished && item.MainEvent {
			items = append(items, item)
		}
	}

	return items
}

// coverTestWEBP is a minimal valid WebP image used for cover uploads.
var coverTestWEBP = []byte{
	'R', 'I', 'F', 'F', 0x00, 0x00, 0x00, 0x00,
	'W', 'E', 'B', 'P', 'V', 'P', '8', ' ',
}

// assertCoverKey checks that a storage key is unique per upload:
// covers/<slug>-<8 lowercase hex>.<ext>.
func assertCoverKey(t *testing.T, key, slug, ext string, msgAndArgs ...any) {
	t.Helper()

	pattern := `^covers/` + regexp.QuoteMeta(slug) + `-[0-9a-f]{8}\.` + regexp.QuoteMeta(ext) + `$`
	assert.Regexp(t, regexp.MustCompile(pattern), key, msgAndArgs...)
}

// newCoverLoggingService builds a cover-enabled NewsService that records logs
// into handler for error-level assertions.
func newCoverLoggingService(
	repo NewsRepository,
	storage ImageStorage,
	handler *captureHandler,
) *NewsService {
	return NewNewsService(repo, slog.New(handler), storage, nil, coverTestPublicBaseURL, nil, nil, nil, nil)
}

// seedCoverArticle stores a draft with the given slug and image URL directly.
func seedCoverArticle(repo *testsupport.StubRepo, slug, imageURL string) *models.News {
	now := time.Now().UTC()
	id := uuid.New()
	news := &models.News{
		ID:        id,
		Slug:      slug,
		Category:  models.CategoryAnalytics,
		Title:     slug,
		Text:      "Повний текст",
		Language:  string(models.LangUA),
		CoverURL:  imageURL,
		CreatedAt: now,
		UpdatedAt: now,
	}
	repo.Items[id] = news

	return news
}

// coverValidationService builds a cover-enabled service wired to handler so
// validation tests can assert that no error-level record is emitted.
func coverValidationService(
	repo *testsupport.StubRepo,
	storage *fakeImageStorage,
	handler *captureHandler,
) *NewsService {
	return newCoverLoggingService(repo, storage, handler)
}

// seedListNews stores n drafts directly and returns them in slug order.
func seedListNews(repo *testsupport.StubRepo, n int) {
	now := time.Now().UTC()
	for i := 0; i < n; i++ {
		id := uuid.New()
		repo.Items[id] = &models.News{
			ID:        id,
			Slug:      string(rune('a'+i)) + "-article",
			Category:  models.CategoryAnalytics,
			Title:     string(rune('a'+i)) + "-article",
			Text:      "Повний текст",
			Language:  string(models.LangUA),
			CreatedAt: now,
			UpdatedAt: now,
		}
	}
}

// countErrorRecords counts the error-level records a service call emitted.
func countErrorRecords(h *captureHandler) int {
	count := 0
	for _, record := range h.records {
		if record.Level >= slog.LevelError {
			count++
		}
	}

	return count
}

// loggingService builds a NewsService wired to handler for log assertions.
func loggingService(repo *testsupport.StubRepo, handler *captureHandler) *NewsService {
	return NewNewsService(repo, slog.New(handler), nil, nil, "", nil, nil, nil, nil)
}

// imageTestGIF is a minimal GIF89a header sniffed as image/gif.
var imageTestGIF = []byte{'G', 'I', 'F', '8', '9', 'a', 0x01, 0x00, 0x01, 0x00, 0x80, 0x00, 0x00}

// newImageTestService builds a NewsService with media, image and fetch storage enabled.
func newImageTestService(
	repo NewsRepository,
	media MediaStorage,
	storage ImageStorage,
	fetcher ImageFetcher,
) *NewsService {
	return NewNewsService(repo, slog.New(&captureHandler{}), storage, media, coverTestPublicBaseURL, fetcher, nil, nil, nil)
}

// imageTestPendingKey builds a valid pending image key with 32 lowercase hex digits.
func imageTestPendingKey(ext string) string {
	return "pending/images/0123456789abcdef0123456789abcdef." + ext
}

// imageTestElevenKeys builds MaxImages+1 distinct valid-shaped pending keys.
func imageTestElevenKeys() []string {
	keys := make([]string, 0, MaxImages+1)
	for i := 0; i < MaxImages+1; i++ {
		keys = append(keys, fmt.Sprintf("pending/images/%032x.jpg", i))
	}

	return keys
}

// imageInputs wraps URL-only image requests in the service's ImageInput type.
func imageInputs(urls ...string) []ImageInput {
	items := make([]ImageInput, 0, len(urls))
	for _, url := range urls {
		items = append(items, ImageInput{URL: url})
	}

	return items
}

// assertImageDstKey checks images/<slug>-<8 lowercase hex>.<ext>.
func assertImageDstKey(t *testing.T, key, slug, ext string, msgAndArgs ...any) {
	t.Helper()

	pattern := `^images/` + regexp.QuoteMeta(slug) + `-[0-9a-f]{8}\.` + regexp.QuoteMeta(ext) + `$`
	assert.Regexp(t, regexp.MustCompile(pattern), key, msgAndArgs...)
}

// seedImageArticle stores a draft with the given slug and images directly.
func seedImageArticle(repo *testsupport.StubRepo, slug string, images []string) *models.News {
	now := time.Now().UTC()
	id := uuid.New()
	news := &models.News{
		ID:        id,
		Slug:      slug,
		Category:  models.CategoryAnalytics,
		Title:     slug,
		Text:      "Повний текст",
		Language:  string(models.LangUA),
		ImageURLs: images,
		CreatedAt: now,
		UpdatedAt: now,
	}
	repo.Items[id] = news

	return news
}

// coverTestPublicBaseURL is the bucket base URL the service treats as its own.
const coverTestPublicBaseURL = "https://cdn.example.com"

// fakeImageStorage records upload and delete calls.
type fakeImageStorage struct {
	uploadURL string
	// echoBase, when set, makes Upload answer with the URL of the key it was given.
	echoBase string
	// taken holds the keys already in the storage: uploading one is errs.ErrConflict.
	taken       map[string]bool
	uploadErr   error
	deleteErr   error
	uploadKeys  []string
	uploadTypes []string
	uploadBody  []byte
	deleteKeys  []string
}

// Upload records the object key, content type and body, then returns uploadURL.
func (f *fakeImageStorage) Upload(
	_ context.Context,
	key string,
	body io.Reader,
	contentType string,
) (string, error) {
	f.uploadKeys = append(f.uploadKeys, key)
	f.uploadTypes = append(f.uploadTypes, contentType)
	if body != nil {
		f.uploadBody, _ = io.ReadAll(body)
	}
	if f.uploadErr != nil {
		return "", f.uploadErr
	}
	if f.taken[key] {
		return "", fmt.Errorf("object %s exists: %w", key, errs.ErrConflict)
	}
	if f.taken == nil {
		f.taken = map[string]bool{}
	}
	f.taken[key] = true
	if f.echoBase != "" {
		return f.echoBase + "/" + key, nil
	}

	return f.uploadURL, nil
}

// Delete records the object key and returns deleteErr.
func (f *fakeImageStorage) Delete(_ context.Context, key string) error {
	f.deleteKeys = append(f.deleteKeys, key)

	return f.deleteErr
}

// deleteCountingRepo records the IDs created and deleted through it.
type deleteCountingRepo struct {
	*testsupport.StubRepo
	createIDs   []uuid.UUID
	deleteCalls int
	deleteIDs   []uuid.UUID
}

// Create delegates to the stub and records the ID of a stored article.
func (r *deleteCountingRepo) Create(ctx context.Context, news *models.News) error {
	if err := r.StubRepo.Create(ctx, news); err != nil {
		return err
	}
	r.createIDs = append(r.createIDs, news.ID)

	return nil
}

// Delete counts the call and delegates to the stub.
func (r *deleteCountingRepo) Delete(ctx context.Context, id uuid.UUID) error {
	r.deleteCalls++
	r.deleteIDs = append(r.deleteIDs, id)

	return r.StubRepo.Delete(ctx, id)
}

// updateCountingRepo records how many times the article was updated.
type updateCountingRepo struct {
	*testsupport.StubRepo
	updateCalls int
}

// Update counts the call and delegates to the stub.
func (r *updateCountingRepo) Update(ctx context.Context, news *models.News) error {
	r.updateCalls++

	return r.StubRepo.Update(ctx, news)
}

// newCoverTestService builds a NewsService with cover storage enabled.
func newCoverTestService(repo NewsRepository, storage ImageStorage) *NewsService {
	return newCoverTestServiceWithFetcher(repo, storage, nil)
}

// newCoverTestServiceWithFetcher builds a cover-enabled NewsService that also
// fetches pasted image URLs into storage.
func newCoverTestServiceWithFetcher(
	repo NewsRepository,
	storage ImageStorage,
	fetcher ImageFetcher,
) *NewsService {
	handler := &captureHandler{}

	return NewNewsService(repo, slog.New(handler), storage, nil, coverTestPublicBaseURL, fetcher, nil, nil, nil)
}

// fetched image signatures used by the fetcher-backed service tests.
var (
	fetchTestJPEG = []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}
	fetchTestPNG  = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}
	fetchTestTIFF = []byte{'I', 'I', 0x2A, 0x00, 0x08, 0x00, 0x00, 0x00}
)

// fakeFetcher records fetched URLs and returns scripted bytes, MIME and error.
type fakeFetcher struct {
	data  []byte
	mime  string
	err   error
	calls []string
}

// fakeFetcher must satisfy the service-owned fetcher contract.
var _ ImageFetcher = (*fakeFetcher)(nil)

// Fetch records the URL and returns the scripted result.
func (f *fakeFetcher) Fetch(_ context.Context, url string) ([]byte, string, error) {
	f.calls = append(f.calls, url)
	if f.err != nil {
		return nil, "", f.err
	}

	return f.data, f.mime, nil
}

// webPTestService builds a NewsService with an optional image processor.
func webPTestService(
	repo NewsRepository,
	storage ImageStorage,
	media MediaStorage,
	fetcher ImageFetcher,
	processor ImageProcessor,
) *NewsService {
	return NewNewsService(repo, slog.New(&captureHandler{}), storage, media, coverTestPublicBaseURL, fetcher, nil, nil, processor)
}

// fakeImageProcessor records every input, in total and per method, and returns a fixed
// WebP payload (or err); fitOutput, when set, is what FitToWebP returns instead.
type fakeImageProcessor struct {
	output      []byte
	fitOutput   []byte
	err         error
	inputs      [][]byte
	coverInputs [][]byte
	fitInputs   [][]byte
}

var _ ImageProcessor = (*fakeImageProcessor)(nil)

// ToWebP records a copy of data and returns the scripted output.
func (p *fakeImageProcessor) ToWebP(data []byte) ([]byte, error) {
	p.coverInputs = append(p.coverInputs, append([]byte(nil), data...))

	return p.record(data, p.output)
}

// FitToWebP records a copy of data and returns the scripted gallery output.
func (p *fakeImageProcessor) FitToWebP(data []byte) ([]byte, error) {
	p.fitInputs = append(p.fitInputs, append([]byte(nil), data...))
	if p.fitOutput != nil {
		return p.record(data, p.fitOutput)
	}

	return p.record(data, p.output)
}

func (p *fakeImageProcessor) record(data []byte, output []byte) ([]byte, error) {
	p.inputs = append(p.inputs, append([]byte(nil), data...))
	if p.err != nil {
		return nil, p.err
	}

	return output, nil
}

// seedSlugArticle stores an article with an explicit slug, bypassing the
// service slug generation so collision layouts can be staged exactly.
func seedSlugArticle(repo *testsupport.StubRepo, slug, title string) *models.News {
	now := time.Now().UTC()
	id := uuid.New()
	news := &models.News{
		ID:        id,
		Slug:      slug,
		Category:  models.CategoryAnalytics,
		Title:     title,
		Text:      "Повний текст",
		Language:  string(models.LangUA),
		CreatedAt: now,
		UpdatedAt: now,
	}
	repo.Items[id] = news

	return news
}

// fakeMediaStorage records MediaStorage calls and returns scripted results.
type fakeMediaStorage struct {
	presignURL  string
	presignErr  error
	presignKeys []string
	presignType []string
	presignSize []int64
	presignTTL  []time.Duration

	inspectSize int64
	inspectHead []byte
	inspectErr  error
	inspectKeys []string
	inspectN    []int

	copyURL string
	copyErr error
	copySrc []string
	copyDst []string

	uploadURL string
	// echoBase, when set, makes Upload and Copy answer with the URL of the key they were given.
	echoBase string
	// taken holds the keys already in the storage: uploading one is errs.ErrConflict.
	taken       map[string]bool
	uploadErr   error
	uploadKeys  []string
	uploadTypes []string
	uploadBody  []byte

	downloadData []byte
	downloadErr  error
	downloadKeys []string
	downloadMax  []int64

	deleteKeys []string
	deleteErr  error
}

// fakeMediaStorage must satisfy the service-owned video contract.
var _ MediaStorage = (*fakeMediaStorage)(nil)

// PresignPut records the key, content type, size and TTL, then returns presignURL.
func (f *fakeMediaStorage) PresignPut(
	_ context.Context,
	key string,
	contentType string,
	size int64,
	ttl time.Duration,
) (string, error) {
	f.presignKeys = append(f.presignKeys, key)
	f.presignType = append(f.presignType, contentType)
	f.presignSize = append(f.presignSize, size)
	f.presignTTL = append(f.presignTTL, ttl)
	if f.presignErr != nil {
		return "", f.presignErr
	}

	return f.presignURL, nil
}

// Inspect records the key and n, then returns the scripted size and head bytes.
func (f *fakeMediaStorage) Inspect(_ context.Context, key string, n int) (int64, []byte, error) {
	f.inspectKeys = append(f.inspectKeys, key)
	f.inspectN = append(f.inspectN, n)
	if f.inspectErr != nil {
		return 0, nil, f.inspectErr
	}

	return f.inspectSize, f.inspectHead, nil
}

// Copy records src/dst and returns copyURL.
func (f *fakeMediaStorage) Copy(_ context.Context, srcKey string, dstKey string) (string, error) {
	f.copySrc = append(f.copySrc, srcKey)
	f.copyDst = append(f.copyDst, dstKey)
	if f.copyErr != nil {
		return "", f.copyErr
	}
	if f.echoBase != "" {
		return f.echoBase + "/" + dstKey, nil
	}

	return f.copyURL, nil
}

// Download records the key and byte cap, then returns the stored bytes or downloadErr.
func (f *fakeMediaStorage) Download(_ context.Context, key string, maxBytes int64) ([]byte, error) {
	f.downloadKeys = append(f.downloadKeys, key)
	f.downloadMax = append(f.downloadMax, maxBytes)
	if f.downloadErr != nil {
		return nil, f.downloadErr
	}

	return f.downloadData, nil
}

// Upload records the object key, content type and body, then returns uploadURL.
func (f *fakeMediaStorage) Upload(
	_ context.Context,
	key string,
	body io.Reader,
	contentType string,
) (string, error) {
	f.uploadKeys = append(f.uploadKeys, key)
	f.uploadTypes = append(f.uploadTypes, contentType)
	if body != nil {
		f.uploadBody, _ = io.ReadAll(body)
	}
	if f.uploadErr != nil {
		return "", f.uploadErr
	}
	if f.taken[key] {
		return "", fmt.Errorf("object %s exists: %w", key, errs.ErrConflict)
	}
	if f.taken == nil {
		f.taken = map[string]bool{}
	}
	f.taken[key] = true
	if f.echoBase != "" {
		return f.echoBase + "/" + key, nil
	}

	return f.uploadURL, nil
}

// Delete records the key and returns deleteErr.
func (f *fakeMediaStorage) Delete(_ context.Context, key string) error {
	f.deleteKeys = append(f.deleteKeys, key)

	return f.deleteErr
}

// newVideoTestService builds a NewsService with media storage enabled.
func newVideoTestService(repo NewsRepository, media MediaStorage) *NewsService {
	return NewNewsService(repo, slog.New(&captureHandler{}), nil, media, coverTestPublicBaseURL, nil, nil, nil, nil)
}

// videoTestMP4Head is a minimal ftyp header: size + "ftyp" at offset 4.
func videoTestMP4Head() []byte {
	head := make([]byte, 32)
	head[4] = 'f'
	head[5] = 't'
	head[6] = 'y'
	head[7] = 'p'
	head[8] = 'i'
	head[9] = 's'
	head[10] = 'o'
	head[11] = 'm'

	return head
}

// videoTestWebMHead is the EBML magic 1A 45 DF A3.
func videoTestWebMHead() []byte {
	return []byte{0x1A, 0x45, 0xDF, 0xA3, 0x93, 0x42, 0x82, 0x88}
}

// videoTestPendingKey builds a valid pending key with 32 lowercase hex digits.
func videoTestPendingKey(ext string) string {
	return "pending/videos/0123456789abcdef0123456789abcdef." + ext
}

// assertVideoDstKey checks videos/<slug>-<8 lowercase hex>.<ext>.
func assertVideoDstKey(t *testing.T, key, slug, ext string, msgAndArgs ...any) {
	t.Helper()

	pattern := `^videos/` + regexp.QuoteMeta(slug) + `-[0-9a-f]{8}\.` + regexp.QuoteMeta(ext) + `$`
	assert.Regexp(t, regexp.MustCompile(pattern), key, msgAndArgs...)
}

// seedVideoArticle stores a draft with the given slug and video directly.
func seedVideoArticle(repo *testsupport.StubRepo, slug string, video *models.Video) *models.News {
	now := time.Now().UTC()
	id := uuid.New()
	news := &models.News{
		ID:        id,
		Slug:      slug,
		Category:  models.CategoryAnalytics,
		Title:     slug,
		Text:      "Повний текст",
		Language:  string(models.LangUA),
		Video:     video,
		CreatedAt: now,
		UpdatedAt: now,
	}
	repo.Items[id] = news

	return news
}

// seededID finds the article ID by slug in the stub repo.
func seededID(repo *testsupport.StubRepo, slug string) uuid.UUID {
	for id, item := range repo.Items {
		if item.Slug == slug {
			return id
		}
	}

	return uuid.Nil
}

// newScheduleTestService builds a NewsService over the shared in-memory repo,
// matching the construction used by the neighbouring service tests.
func newScheduleTestService() (*NewsService, *testsupport.StubRepo) {
	repo := testsupport.NewStubRepo()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	return NewNewsService(repo, logger, nil, nil, "", nil, nil, nil, nil), repo
}

// scheduledInput is a valid article with the given planned publication time.
func scheduledInput(at *time.Time) NewsInput {
	return NewsInput{
		Category: models.CategoryAnalytics,
		Title:    "Запланована стаття",
		Text:     "Повний текст",
		// A scheduled article is published later, so it needs an SEO description now.
		MetaDescription: "Запланована стаття: головне",
		PublishAt:       at,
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

// seoValidationField extracts the field a field-scoped validation error names.
func seoValidationField(t *testing.T, err error) string {
	t.Helper()

	var validationErr *errs.ValidationError
	require.True(t, errors.As(err, &validationErr), "expected *errs.ValidationError, got %v", err)

	return validationErr.Field
}

// seoTags builds n distinct tags, short enough to pass every tag rule.
// validSeoInput is an input that passes validateNews before the new fields are set.
func validSeoInput() NewsInput {
	input := validInput()
	input.Language = string(models.LangUA)

	return input
}

func seoTags(n int) []string {
	tags := make([]string, 0, n)
	for i := 0; i < n; i++ {
		tags = append(tags, "tag"+string(rune('a'+i)))
	}

	return tags
}

type savedTranslation struct {
	newsID uuid.UUID
	lang   models.Lang
	text   models.TranslationText
}

type retranslateCall struct {
	newsID uuid.UUID
	lang   models.Lang
}

// fakeNewsTranslationStore keeps translation rows in memory so a saved or
// re-queued row is visible through the next read, like a real store would be.
type fakeNewsTranslationStore struct {
	rows map[uuid.UUID]map[models.Lang]*models.Translation

	listCalls      int
	lastListIDs    []uuid.UUID
	saves          []savedTranslation
	retranslates   []retranslateCall
	listErr        error
	saveErr        error
	retranslateErr error
}

var _ NewsTranslationStore = (*fakeNewsTranslationStore)(nil)

func newFakeNewsTranslationStore() *fakeNewsTranslationStore {
	return &fakeNewsTranslationStore{rows: map[uuid.UUID]map[models.Lang]*models.Translation{}}
}

func (f *fakeNewsTranslationStore) ListTranslations(
	_ context.Context,
	newsIDs []uuid.UUID,
) (map[uuid.UUID]map[models.Lang]*models.Translation, error) {
	f.listCalls++
	f.lastListIDs = append([]uuid.UUID(nil), newsIDs...)
	if f.listErr != nil {
		return nil, f.listErr
	}

	result := map[uuid.UUID]map[models.Lang]*models.Translation{}
	for _, id := range newsIDs {
		for lang, translation := range f.rows[id] {
			if result[id] == nil {
				result[id] = map[models.Lang]*models.Translation{}
			}
			copied := *translation
			result[id][lang] = &copied
		}
	}

	return result, nil
}

func (f *fakeNewsTranslationStore) SaveTranslation(
	_ context.Context,
	newsID uuid.UUID,
	lang models.Lang,
	text models.TranslationText,
) error {
	f.saves = append(f.saves, savedTranslation{newsID: newsID, lang: lang, text: text})
	if f.saveErr != nil {
		return f.saveErr
	}
	if f.rows[newsID] == nil {
		f.rows[newsID] = map[models.Lang]*models.Translation{}
	}
	f.rows[newsID][lang] = &models.Translation{
		Lang:            lang,
		TranslationText: text,
		Status:          models.TranslationDone,
		Manual:          true,
		UpdatedAt:       fixedTranslationNow,
	}

	return nil
}

func (f *fakeNewsTranslationStore) Retranslate(_ context.Context, newsID uuid.UUID, lang models.Lang) error {
	f.retranslates = append(f.retranslates, retranslateCall{newsID: newsID, lang: lang})
	if f.retranslateErr != nil {
		return f.retranslateErr
	}
	if f.rows[newsID] == nil {
		f.rows[newsID] = map[models.Lang]*models.Translation{}
	}
	f.rows[newsID][lang] = &models.Translation{
		Lang:      lang,
		Status:    models.TranslationPending,
		Manual:    false,
		UpdatedAt: fixedTranslationNow,
	}

	return nil
}

type countingNotifier struct{ calls int }

func (n *countingNotifier) Notify() { n.calls++ }

func newsTranslationService(
	repo *testsupport.StubRepo,
	store NewsTranslationStore,
	notifier TranslationNotifier,
) *NewsService {
	return NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, "", nil, store, notifier, nil)
}

// seedTranslatedArticle stores an article directly with the given original language.
func seedTranslatedArticle(repo *testsupport.StubRepo, slug string, language string) *models.News {
	now := time.Now().UTC()
	id := uuid.New()
	news := &models.News{
		ID:        id,
		Slug:      slug,
		Category:  models.CategoryAnalytics,
		Title:     slug,
		Text:      "Повний текст",
		Language:  language,
		Status:    models.StatusPublished,
		CreatedAt: now,
		UpdatedAt: now,
	}
	repo.Items[id] = news

	return news
}

// langRecordingRepo counts localized and plain reads separately so a test can
// tell whether GetPublishedBySlug used the localized query.
type langRecordingRepo struct {
	*testsupport.StubRepo
	localizedCalls int
	bySlugCalls    int
	publishedCalls int
	homeCalls      int
	heroCalls      int
	searchCalls    int
}

func (r *langRecordingRepo) GetBySlug(ctx context.Context, slug string) (*models.News, error) {
	r.bySlugCalls++

	return r.StubRepo.GetBySlug(ctx, slug)
}

func (r *langRecordingRepo) GetLocalizedBySlug(
	ctx context.Context,
	slug string,
	lang models.Lang,
) (*models.News, error) {
	r.localizedCalls++

	return r.StubRepo.GetLocalizedBySlug(ctx, slug, lang)
}

func (r *langRecordingRepo) ListPublished(ctx context.Context, filter models.ListFilter) ([]*models.News, error) {
	r.publishedCalls++

	return r.StubRepo.ListPublished(ctx, filter)
}

func (r *langRecordingRepo) ListHomeFeed(ctx context.Context, filter models.ListFilter) ([]*models.News, error) {
	r.homeCalls++

	return r.StubRepo.ListHomeFeed(ctx, filter)
}

func (r *langRecordingRepo) GetHero(ctx context.Context, lang models.Lang) (*models.News, error) {
	r.heroCalls++

	return r.StubRepo.GetHero(ctx, lang)
}

func (r *langRecordingRepo) SearchPublished(
	ctx context.Context,
	query string,
	lang models.Lang,
	limit int,
) ([]*models.News, error) {
	r.searchCalls++

	return r.StubRepo.SearchPublished(ctx, query, lang, limit)
}

func newPublicTestService() (*NewsService, *testsupport.StubRepo, *captureHandler) {
	repo := testsupport.NewStubRepo()
	handler := &captureHandler{}

	return NewNewsService(repo, slog.New(handler), nil, nil, "", nil, nil, nil, nil), repo, handler
}

// createPublished stores a published article and returns it.
func createPublished(t *testing.T, svc *NewsService, title string) *models.News {
	t.Helper()

	input := validInput()
	input.Title = title
	input.MetaDescription = "Опис: " + title
	input.Status = models.StatusPublished

	created, err := svc.Create(context.Background(), input)
	require.NoError(t, err)

	return created
}

// publishedDetailService is the contract the public article page needs.
// Asserting it keeps these tests compiling until the method exists.
type publishedDetailService interface {
	GetPublishedBySlug(ctx context.Context, slug string, lang string) (*models.News, error)
}

// requirePublishedDetail returns svc as a publishedDetailService.
func requirePublishedDetail(t *testing.T, svc *NewsService) publishedDetailService {
	t.Helper()

	detail, ok := any(svc).(publishedDetailService)
	require.True(t, ok, "NewsService must implement GetPublishedBySlug(ctx, slug, lang)")

	return detail
}

// searchFakeRepo records every search call and returns canned results.
// It implements NewsRepository including the planned SearchPublished method.
type searchFakeRepo struct {
	items     []*models.News
	searchErr error

	searchCalls int
	lastQuery   string
	lastLimit   int
	lastLang    models.Lang
}

var _ NewsRepository = (*searchFakeRepo)(nil)

func (r *searchFakeRepo) Create(context.Context, *models.News) error { return nil }

func (r *searchFakeRepo) GetBySlug(context.Context, string) (*models.News, error) {
	return nil, errs.ErrNewsNotFound
}

func (r *searchFakeRepo) GetLocalizedBySlug(_ context.Context, slug string, lang models.Lang) (*models.News, error) {
	return r.GetBySlug(context.Background(), slug)
}

func (r *searchFakeRepo) List(context.Context, models.ListFilter) ([]*models.News, error) {
	return nil, nil
}

func (r *searchFakeRepo) ListPublished(context.Context, models.ListFilter) ([]*models.News, error) {
	return nil, nil
}

func (r *searchFakeRepo) ListPublishedSitemap(context.Context) ([]models.SitemapArticle, error) {
	return nil, nil
}

func (r *searchFakeRepo) ListHomeFeed(context.Context, models.ListFilter) ([]*models.News, error) {
	return nil, nil
}

func (r *searchFakeRepo) GetHero(context.Context, models.Lang) (*models.News, error) {
	return nil, nil
}

func (r *searchFakeRepo) Update(context.Context, *models.News) error { return nil }

func (r *searchFakeRepo) Delete(context.Context, uuid.UUID) error { return nil }

func (r *searchFakeRepo) ListArchiveImages(
	context.Context,
	[]string,
	string,
	int,
	int,
) ([]*models.ArchiveImage, error) {
	return nil, nil
}

func (r *searchFakeRepo) AddArchiveImage(context.Context, *models.ArchiveImage) error { return nil }

func (r *searchFakeRepo) SlugTaken(context.Context, string, uuid.UUID) (bool, error) {
	return false, nil
}

func (r *searchFakeRepo) FindSEODuplicates(
	context.Context,
	uuid.UUID,
	string,
	string,
) (models.SEODuplicates, error) {
	return models.SEODuplicates{}, nil
}

func (r *searchFakeRepo) SearchPublished(
	_ context.Context,
	query string,
	lang models.Lang,
	limit int,
) ([]*models.News, error) {
	r.searchCalls++
	r.lastQuery = query
	r.lastLang = lang
	r.lastLimit = limit
	if r.searchErr != nil {
		return nil, r.searchErr
	}

	return r.items, nil
}

func newSearchTestService(repo *searchFakeRepo) *NewsService {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	return NewNewsService(repo, logger, nil, nil, "", nil, nil, nil, nil)
}

// --- Create/Get/List/Update/Delete: core article rules and validation ---
// Covers creation, reads, listing, updates and deletes, including validation.

func TestCreate_GeneratesSlugAndDefaults(t *testing.T) {
	svc, repo := newTestService()

	created, err := svc.Create(context.Background(), validInput())
	require.NoError(t, err)
	assert.Equal(t, "uriad-skhvalyv-novyi-biudzhet", created.Slug)
	assert.Equal(t, string(models.LangUA), created.Language, "an empty language defaults to uk")
	assert.Equal(t, models.StatusDraft, created.Status)
	assert.NotZero(t, created.ID)
	assert.Len(t, repo.Items, 1)
}

func TestCreate_RejectsTitleWithoutTransliteration(t *testing.T) {
	svc, _ := newTestService()

	input := validInput()
	input.Title = "🔥🔥🔥"

	_, err := svc.Create(context.Background(), input)
	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
}

func TestCreate_Validation(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(input *NewsInput)
	}{
		{"empty title", func(in *NewsInput) { in.Title = "" }},
		{"unknown category", func(in *NewsInput) { in.Category = models.Category("Фантастика") }},
		{"unknown status", func(in *NewsInput) { in.Status = models.Status("archived") }},
		{"published without text", func(in *NewsInput) { in.Status = models.StatusPublished; in.Text = "" }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, _ := newTestService()
			input := validInput()
			tt.mutate(&input)

			_, err := svc.Create(context.Background(), input)
			require.Error(t, err)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
		})
	}
}

func TestCreate_ReturnsFieldScopedValidationError(t *testing.T) {
	svc, _ := newTestService()

	input := validInput()
	input.Status = models.StatusPublished
	input.Text = ""

	_, err := svc.Create(context.Background(), input)
	require.Error(t, err)

	var validationErr *errs.ValidationError
	require.True(t, errors.As(err, &validationErr), "expected *errs.ValidationError, got %v", err)
	assert.Equal(t, "text", validationErr.Field)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput))
}

func TestCreate_AllowsDraftWithoutText(t *testing.T) {
	svc, _ := newTestService()

	input := validInput()
	input.Text = ""

	created, err := svc.Create(context.Background(), input)
	require.NoError(t, err)
	assert.Equal(t, models.StatusDraft, created.Status)
}

func TestCreate_AcceptsNewCategories(t *testing.T) {
	tests := []struct {
		name     string
		category models.Category
	}{
		{"economics", models.CategoryEconomics},
		{"politics", models.CategoryPolitics},
		{"regional", models.CategoryRegional},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newTestService()

			input := validInput()
			input.Category = tt.category

			created, err := svc.Create(context.Background(), input)
			require.NoError(t, err, "a new rubric must pass category validation")
			assert.Equal(t, tt.category, created.Category)
			assert.Contains(t, repo.Items, created.ID)
		})
	}
}

func TestCreate_PublishSetsPublishedAt(t *testing.T) {
	svc, _ := newTestService()

	input := validInput()
	input.Status = models.StatusPublished

	created, err := svc.Create(context.Background(), input)
	require.NoError(t, err)
	require.NotNil(t, created.PublishedAt)
}

func TestCreate_PersistsMainEvent(t *testing.T) {
	svc, repo := newTestService()

	input := validInput()
	input.MainEvent = true
	created, err := svc.Create(context.Background(), input)
	require.NoError(t, err)

	assert.True(t, created.MainEvent)
	require.Contains(t, repo.Items, created.ID)
	assert.True(t, repo.Items[created.ID].MainEvent)
}

func TestCreate_PublishedMainEventReplacesPrevious(t *testing.T) {
	svc, repo := newTestService()

	previousInput := validInput()
	previousInput.Title = "Перша головна подія"
	previousInput.MetaDescription = "Опис: " + "Перша головна подія"
	previousInput.Status = models.StatusPublished
	previousInput.MainEvent = true
	_, err := svc.Create(context.Background(), previousInput)
	require.NoError(t, err)

	replacementInput := validInput()
	replacementInput.Title = "Друга головна подія"
	replacementInput.MetaDescription = "Опис: " + "Друга головна подія"
	replacementInput.Status = models.StatusPublished
	replacementInput.MainEvent = true
	replacement, err := svc.Create(context.Background(), replacementInput)
	require.NoError(t, err)

	mainEvents := publishedMainEventItems(repo)
	require.Len(t, mainEvents, 1, "exactly one published article may remain the main event")
	assert.Equal(t, replacement.ID, mainEvents[0].ID)
}

func TestCreate_MainEventDraftDoesNotReplacePublished(t *testing.T) {
	svc, repo := newTestService()

	publishedInput := validInput()
	publishedInput.Title = "Опублікована головна подія"
	publishedInput.Status = models.StatusPublished
	publishedInput.MainEvent = true
	published, err := svc.Create(context.Background(), publishedInput)
	require.NoError(t, err)

	draftInput := validInput()
	draftInput.Title = "Чернетка головної події"
	draftInput.MainEvent = true
	draft, err := svc.Create(context.Background(), draftInput)
	require.NoError(t, err)

	mainEvents := publishedMainEventItems(repo)
	require.Len(t, mainEvents, 1, "a main-event draft must not displace the published main event")
	assert.Equal(t, published.ID, mainEvents[0].ID)
	assert.True(t, repo.Items[draft.ID].MainEvent, "main-event intent must be retained on the draft")
}

func TestCreate_MainEventPerCategory(t *testing.T) {
	svc, repo := newTestService()

	newsInput := validInput()
	newsInput.Category = models.CategoryAnalytics
	newsInput.Title = "Головна подія в міжнародних новинах"
	newsInput.MetaDescription = "Опис: " + "Головна подія в міжнародних новинах"
	newsInput.Status = models.StatusPublished
	newsInput.MainEvent = true
	newsArticle, err := svc.Create(context.Background(), newsInput)
	require.NoError(t, err)

	sportInput := validInput()
	sportInput.Category = models.CategoryInsides
	sportInput.Title = "Головна подія у спорті"
	sportInput.MetaDescription = "Опис: " + "Головна подія у спорті"
	sportInput.Status = models.StatusPublished
	sportInput.MainEvent = true
	sportArticle, err := svc.Create(context.Background(), sportInput)
	require.NoError(t, err)

	require.NotEqual(t, newsArticle.Slug, sportArticle.Slug)

	storedNews, err := repo.GetBySlug(context.Background(), newsArticle.Slug)
	require.NoError(t, err)
	assert.True(t, storedNews.MainEvent,
		"a main event in Міжнародні новини must survive a main event in Спорт")
	assert.True(t, repo.Items[newsArticle.ID].MainEvent)

	storedSport, err := repo.GetBySlug(context.Background(), sportArticle.Slug)
	require.NoError(t, err)
	assert.True(t, storedSport.MainEvent)

	assert.Len(t, publishedMainEventItems(repo), 2,
		"each category may keep its own published main event")
}

func TestCreate_RejectsRemovedNewsRubric(t *testing.T) {
	svc, repo := newTestService()

	input := validInput()
	input.Category = models.Category("Новини")

	_, err := svc.Create(context.Background(), input)
	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Empty(t, repo.Items, "a rejected category must not reach the repository")
}

func TestUpdate_RejectsRemovedNewsRubric(t *testing.T) {
	svc, repo := newTestService()

	created, err := svc.Create(context.Background(), validInput())
	require.NoError(t, err)

	input := validInput()
	input.Category = models.Category("Новини")

	_, err = svc.Update(context.Background(), created.Slug, input)
	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)

	stored, err := repo.GetBySlug(context.Background(), created.Slug)
	require.NoError(t, err)
	assert.Equal(t, models.CategoryAnalytics, stored.Category,
		"a rejected update must not change the stored category")
}

func TestCreate_RejectsBlankTitle(t *testing.T) {
	svc, _ := newTestService()

	input := validInput()
	input.Title = "   "

	_, err := svc.Create(context.Background(), input)
	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
}

func TestCreate_TrimsTitle(t *testing.T) {
	svc, _ := newTestService()

	input := validInput()
	input.Title = "  Уряд схвалив бюджет  "

	created, err := svc.Create(context.Background(), input)
	require.NoError(t, err)
	assert.Equal(t, "Уряд схвалив бюджет", created.Title)
}

func TestGetBySlug_NotFound(t *testing.T) {
	svc, _ := newTestService()

	_, err := svc.GetBySlug(context.Background(), "missing-article")
	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
}

func TestList_ValidatesPagination(t *testing.T) {
	svc, _ := newTestService()

	_, err := svc.List(context.Background(), 0, 10, "", "")
	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput))

	_, err = svc.List(context.Background(), 1, 0, "", "")
	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput))
}

func TestList_ClampsLimitToMax(t *testing.T) {
	svc, repo := newTestService()

	result, err := svc.List(context.Background(), 1, 100000, "", "")
	require.NoError(t, err)
	assert.Equal(t, MaxPageLimit, result.Limit)
	assert.Equal(t, MaxPageLimit+1, repo.LastFilter.Limit)
	assert.Equal(t, 0, repo.LastFilter.Offset)
}

func TestList_RejectsUnknownStatus(t *testing.T) {
	svc, _ := newTestService()

	_, err := svc.List(context.Background(), 1, 10, "archived", "")
	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput))
}

func TestList_EmptyStatusMeansNoFilter(t *testing.T) {
	svc, repo := newTestService()

	_, err := svc.List(context.Background(), 1, 10, "", "")
	require.NoError(t, err)
	assert.Nil(t, repo.LastFilter.Status)
}

func TestUpdate_NotFound(t *testing.T) {
	svc, _ := newTestService()

	_, err := svc.Update(context.Background(), "missing-article", validInput())
	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
}

func TestUpdate_KeepsPublishedAtWhenRevertingToDraft(t *testing.T) {
	svc, _ := newTestService()

	input := validInput()
	input.Status = models.StatusPublished
	created, err := svc.Create(context.Background(), input)
	require.NoError(t, err)
	require.NotNil(t, created.PublishedAt)
	publishedAt := *created.PublishedAt

	update := validInput()
	update.Status = models.StatusDraft
	updated, err := svc.Update(context.Background(), created.Slug, update)
	require.NoError(t, err)
	require.NotNil(t, updated.PublishedAt)
	assert.Equal(t, publishedAt, *updated.PublishedAt, "published_at must survive reverting to draft")
}

func TestUpdate_AdvancesUpdatedAt(t *testing.T) {
	svc, _ := newTestService()

	created, err := svc.Create(context.Background(), validInput())
	require.NoError(t, err)

	time.Sleep(time.Millisecond)

	updated, err := svc.Update(context.Background(), created.Slug, validInput())
	require.NoError(t, err)

	assert.True(t, updated.UpdatedAt.After(created.UpdatedAt), "update must advance updated_at")
}

func TestUpdate_PreservesCreatedAt(t *testing.T) {
	svc, _ := newTestService()

	created, err := svc.Create(context.Background(), validInput())
	require.NoError(t, err)

	updated, err := svc.Update(context.Background(), created.Slug, validInput())
	require.NoError(t, err)

	assert.Equal(t, created.CreatedAt, updated.CreatedAt, "update must keep created_at")
}

func TestUpdate_DoesNotOverwritePublishedAt(t *testing.T) {
	svc, _ := newTestService()

	input := validInput()
	input.Status = models.StatusPublished
	created, err := svc.Create(context.Background(), input)
	require.NoError(t, err)
	publishedAt := *created.PublishedAt

	update := validInput()
	update.Status = models.StatusPublished
	updated, err := svc.Update(context.Background(), created.Slug, update)
	require.NoError(t, err)
	require.NotNil(t, updated.PublishedAt)
	assert.Equal(t, publishedAt, *updated.PublishedAt)
}

func TestUpdate_FirstPublicationSetsPublishedAt(t *testing.T) {
	svc, _ := newTestService()

	created, err := svc.Create(context.Background(), validInput())
	require.NoError(t, err)
	require.Nil(t, created.PublishedAt)

	update := validInput()
	update.Status = models.StatusPublished

	updated, err := svc.Update(context.Background(), created.Slug, update)
	require.NoError(t, err)
	require.NotNil(t, updated.PublishedAt, "first publication must set published_at")
}

func TestUpdate_PersistsMainEvent(t *testing.T) {
	svc, repo := newTestService()

	created, err := svc.Create(context.Background(), validInput())
	require.NoError(t, err)

	update := validInput()
	update.MainEvent = true
	updated, err := svc.Update(context.Background(), created.Slug, update)
	require.NoError(t, err)

	assert.True(t, updated.MainEvent)
	assert.True(t, repo.Items[created.ID].MainEvent)
}

// --- Hero: the site-wide «Головна подія» flag is stored on create and update ---
// Rotation itself lives in the repository; the service only maps the input flag.

func TestCreate_PersistsHero(t *testing.T) {
	svc, repo := newTestService()

	input := validInput()
	input.Hero = true
	created, err := svc.Create(context.Background(), input)
	require.NoError(t, err)

	assert.True(t, created.Hero)
	require.Contains(t, repo.Items, created.ID)
	assert.True(t, repo.Items[created.ID].Hero)
}

func TestUpdate_PersistsHero(t *testing.T) {
	svc, repo := newTestService()

	created, err := svc.Create(context.Background(), validInput())
	require.NoError(t, err)

	update := validInput()
	update.Hero = true
	updated, err := svc.Update(context.Background(), created.Slug, update)
	require.NoError(t, err)

	assert.True(t, updated.Hero)
	assert.True(t, repo.Items[created.ID].Hero)
}

func TestUpdate_HeroDraftPublishDisplacesPublishedHero(t *testing.T) {
	svc, repo := newTestService()
	ctx := context.Background()

	publishedInput := validInput()
	publishedInput.Title = "Перша геройська подія"
	publishedInput.MetaDescription = "Опис: " + "Перша геройська подія"
	publishedInput.Status = models.StatusPublished
	publishedInput.Hero = true
	published, err := svc.Create(ctx, publishedInput)
	require.NoError(t, err)

	draftInput := validInput()
	draftInput.Title = "Друга геройська подія"
	draftInput.MetaDescription = "Опис: " + "Друга геройська подія"
	draftInput.Hero = true
	draft, err := svc.Create(ctx, draftInput)
	require.NoError(t, err)

	assert.True(t, repo.Items[published.ID].Hero,
		"a hero draft must not displace the published hero")
	assert.True(t, repo.Items[draft.ID].Hero,
		"hero intent must be retained on the draft")

	publishInput := draftInput
	publishInput.Status = models.StatusPublished
	publishInput.Hero = true
	updated, err := svc.Update(ctx, draft.Slug, publishInput)
	require.NoError(t, err)

	assert.True(t, updated.Hero)
	assert.True(t, repo.Items[updated.ID].Hero, "the published draft must become the hero")
	assert.False(t, repo.Items[published.ID].Hero, "the previous published hero must be cleared")

	var heroes []uuid.UUID
	for id, item := range repo.Items {
		if item.Status == models.StatusPublished && item.Hero {
			heroes = append(heroes, id)
		}
	}
	require.Len(t, heroes, 1, "exactly one published article may remain the hero")
	assert.Equal(t, updated.ID, heroes[0])
}

func TestUpdate_PublishedMainEventReplacesPrevious(t *testing.T) {
	svc, repo := newTestService()

	previousInput := validInput()
	previousInput.Title = "Перша головна подія"
	previousInput.MetaDescription = "Опис: " + "Перша головна подія"
	previousInput.Status = models.StatusPublished
	previousInput.MainEvent = true
	_, err := svc.Create(context.Background(), previousInput)
	require.NoError(t, err)

	targetInput := validInput()
	targetInput.Title = "Друга головна подія"
	targetInput.MetaDescription = "Опис: " + "Друга головна подія"
	targetInput.Status = models.StatusPublished
	target, err := svc.Create(context.Background(), targetInput)
	require.NoError(t, err)

	updateInput := targetInput
	updateInput.MainEvent = true
	updated, err := svc.Update(context.Background(), target.Slug, updateInput)
	require.NoError(t, err)

	mainEvents := publishedMainEventItems(repo)
	require.Len(t, mainEvents, 1, "exactly one published article may remain the main event")
	assert.Equal(t, updated.ID, mainEvents[0].ID)
}

func TestUpdate_MainEventDraftDoesNotReplacePublished(t *testing.T) {
	svc, repo := newTestService()

	publishedInput := validInput()
	publishedInput.Title = "Опублікована головна подія"
	publishedInput.Status = models.StatusPublished
	publishedInput.MainEvent = true
	published, err := svc.Create(context.Background(), publishedInput)
	require.NoError(t, err)

	draftInput := validInput()
	draftInput.Title = "Чернетка головної події"
	draft, err := svc.Create(context.Background(), draftInput)
	require.NoError(t, err)

	updateInput := draftInput
	updateInput.MainEvent = true
	updated, err := svc.Update(context.Background(), draft.Slug, updateInput)
	require.NoError(t, err)

	mainEvents := publishedMainEventItems(repo)
	require.Len(t, mainEvents, 1, "a main-event draft must not displace the published main event")
	assert.Equal(t, published.ID, mainEvents[0].ID)
	assert.True(t, updated.MainEvent, "main-event intent must be retained on the draft")
	assert.True(t, repo.Items[draft.ID].MainEvent)
}

func TestUpdate_AppliesEditableFields(t *testing.T) {
	svc, _ := newTestService()

	created, err := svc.Create(context.Background(), validInput())
	require.NoError(t, err)

	update := validInput()
	update.Title = "Оновлений заголовок"
	update.Category = models.CategoryAnalytics
	update.Description = "Новий опис"
	update.CoverURL = "https://example.com/cover.jpg"

	updated, err := svc.Update(context.Background(), created.Slug, update)
	require.NoError(t, err)
	assert.Equal(t, "Оновлений заголовок", updated.Title)
	assert.Equal(t, models.CategoryAnalytics, updated.Category)
	assert.Equal(t, "Новий опис", updated.Description)
	assert.Equal(t, "https://example.com/cover.jpg", updated.CoverURL)
}

func TestDelete_NotFound(t *testing.T) {
	svc, _ := newTestService()

	err := svc.Delete(context.Background(), "missing-article")
	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
}

func TestCreate_LogsFailureWithFunctionContext(t *testing.T) {
	repo := testsupport.NewStubRepo()
	repo.CreateErr = errors.New("db is down")
	handler := &captureHandler{}
	svc := NewNewsService(repo, slog.New(handler), nil, nil, "", nil, nil, nil, nil)

	_, err := svc.Create(context.Background(), validInput())
	require.Error(t, err)
	assert.True(t, handler.hasFC("newsService_Create"), "expected a log record carrying the fc identifier")
}

func TestListPublished_ValidCategoryReachesFilter(t *testing.T) {
	tests := []struct {
		name     string
		category models.Category
	}{
		{"international", models.CategoryAnalytics},
		{"sport", models.CategoryInsides},
		{"interview", models.CategoryImportant},
		{"economics", models.CategoryEconomics},
		{"politics", models.CategoryPolitics},
		{"regional", models.CategoryRegional},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newTestService()

			result, err := svc.ListPublished(context.Background(), 1, 10, string(tt.category), "")
			require.NoError(t, err)

			require.NotNil(t, repo.LastPublishedFilter.Category,
				"a valid category must be forwarded to the repository")
			assert.Equal(t, tt.category, *repo.LastPublishedFilter.Category,
				"the filter must carry the exact category value")
			assert.Equal(t, 1, result.Page)
			assert.Equal(t, 10, result.Limit)
		})
	}
}

func TestListPublished_EmptyCategoryLeavesFilterNil(t *testing.T) {
	svc, repo := newTestService()

	_, err := svc.ListPublished(context.Background(), 1, 10, "", "")
	require.NoError(t, err)

	assert.Nil(t, repo.LastPublishedFilter.Category,
		"an omitted category must leave the filter unfiltered")
}

func TestListPublished_RejectsUnknownCategory(t *testing.T) {
	tests := []struct {
		name     string
		category string
	}{
		{"unknown rubric", "Фантастика"},
		{"removed news rubric", "Новини"},
		{"lowercase sport", "спорт"},
		{"trailing space", "Спорт "},
		{"arbitrary text", "unknown"},
		{"old investigation rubric", "Про нас"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newTestService()

			_, err := svc.ListPublished(context.Background(), 1, 10, tt.category, "")

			require.Error(t, err)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Equal(t, models.ListFilter{}, repo.LastPublishedFilter,
				"an unknown category must not reach the repository")
		})
	}
}

func TestListPublished_UnknownCategorySkipsRepositoryEvenOnFailure(t *testing.T) {
	cause := errors.New("db is down")
	svc, repo := newTestService()
	repo.ListPublishedErr = cause

	_, err := svc.ListPublished(context.Background(), 1, 10, "Фантастика", "")

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.False(t, errors.Is(err, cause),
		"category validation must happen before any repository access")
	assert.Equal(t, models.ListFilter{}, repo.LastPublishedFilter,
		"an unknown category must not reach the repository")
}

func TestList_ValidCategoryReachesFilter(t *testing.T) {
	tests := []struct {
		name     string
		category models.Category
	}{
		{"international", models.CategoryAnalytics},
		{"sport", models.CategoryInsides},
		{"interview", models.CategoryImportant},
		{"economics", models.CategoryEconomics},
		{"politics", models.CategoryPolitics},
		{"regional", models.CategoryRegional},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newTestService()

			result, err := svc.List(context.Background(), 1, 10, "", string(tt.category))
			require.NoError(t, err)

			require.NotNil(t, repo.LastFilter.Category,
				"a valid category must be forwarded to the repository")
			assert.Equal(t, tt.category, *repo.LastFilter.Category,
				"the filter must carry the exact category value")
			assert.Nil(t, repo.LastFilter.Status,
				"an omitted status must leave the filter unfiltered")
			assert.Equal(t, 1, result.Page)
			assert.Equal(t, 10, result.Limit)
		})
	}
}

func TestList_EmptyCategoryLeavesFilterNil(t *testing.T) {
	svc, repo := newTestService()

	_, err := svc.List(context.Background(), 1, 10, "", "")
	require.NoError(t, err)

	assert.Nil(t, repo.LastFilter.Category,
		"an omitted category must leave the filter unfiltered")
}

func TestList_RejectsUnknownCategory(t *testing.T) {
	tests := []struct {
		name     string
		category string
	}{
		{"unknown rubric", "Фантастика"},
		{"removed news rubric", "Новини"},
		{"lowercase sport", "спорт"},
		{"trailing space", "Спорт "},
		{"arbitrary text", "unknown"},
		{"old investigation rubric", "Про нас"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newTestService()

			_, err := svc.List(context.Background(), 1, 10, "", tt.category)

			require.Error(t, err)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Equal(t, models.ListFilter{}, repo.LastFilter,
				"an unknown category must not reach the repository")
		})
	}
}

func TestList_StatusAndCategoryTogetherPopulateFilter(t *testing.T) {
	svc, repo := newTestService()

	result, err := svc.List(context.Background(), 2, 5, string(models.StatusPublished), string(models.CategoryInsides))
	require.NoError(t, err)

	require.NotNil(t, repo.LastFilter.Status,
		"a valid status must be forwarded to the repository")
	assert.Equal(t, models.StatusPublished, *repo.LastFilter.Status)
	require.NotNil(t, repo.LastFilter.Category,
		"a valid category must be forwarded to the repository")
	assert.Equal(t, models.CategoryInsides, *repo.LastFilter.Category)
	assert.Equal(t, 2, result.Page)
	assert.Equal(t, 5, result.Limit)
}

func TestList_UnknownCategorySkipsRepositoryEvenOnFailure(t *testing.T) {
	cause := errors.New("db is down")
	svc, repo := newTestService()
	repo.ListErr = cause

	_, err := svc.List(context.Background(), 1, 10, "", "Фантастика")

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.False(t, errors.Is(err, cause),
		"category validation must happen before any repository access")
	assert.Equal(t, models.ListFilter{}, repo.LastFilter,
		"an unknown category must not reach the repository")
}

// --- Pagination: has_more ---
// The repository gets limit+1 rows; the extra row is trimmed and sets has_more.

func TestList_RequestsExtraRowForNextPage(t *testing.T) {
	tests := []struct {
		name       string
		page       int
		limit      int
		wantLimit  int
		wantOffset int
	}{
		{"first page", 1, 10, 11, 0},
		{"second page", 2, 10, 11, 10},
		{"third page small limit", 3, 2, 3, 4},
		{"clamped limit", 1, 100000, MaxPageLimit + 1, 0},
		{"clamped limit later page", 3, 100000, MaxPageLimit + 1, 2 * MaxPageLimit},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newTestService()

			result, err := svc.List(context.Background(), tt.page, tt.limit, "", "")

			require.NoError(t, err)
			assert.Equal(t, tt.wantLimit, repo.LastFilter.Limit,
				"the repository must receive one extra row to detect a next page")
			assert.Equal(t, tt.wantOffset, repo.LastFilter.Offset)
			assert.False(t, result.HasMore, "an empty repository has no next page")
		})
	}
}

func TestList_TrimsExtraRowAndSetsHasMore(t *testing.T) {
	svc, repo := newTestService()
	seedListNews(repo, 3)

	result, err := svc.List(context.Background(), 1, 2, "", "")

	require.NoError(t, err)
	require.Len(t, result.Items, 2, "the extra probe row must be trimmed from the result")
	assert.True(t, result.HasMore, "three rows with limit 2 must report a next page")
	assert.Equal(t, 1, result.Page)
	assert.Equal(t, 2, result.Limit)
}

func TestList_HasMoreFalseWhenFittingInLimit(t *testing.T) {
	tests := []struct {
		name   string
		stored int
		limit  int
	}{
		{"fewer than limit", 1, 2},
		{"exactly limit", 2, 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newTestService()
			seedListNews(repo, tt.stored)

			result, err := svc.List(context.Background(), 1, tt.limit, "", "")

			require.NoError(t, err)
			assert.Len(t, result.Items, tt.stored)
			assert.False(t, result.HasMore)
		})
	}
}

func TestList_SecondPageHasMore(t *testing.T) {
	svc, repo := newTestService()
	seedListNews(repo, 5)

	result, err := svc.List(context.Background(), 2, 2, "", "")

	require.NoError(t, err)
	assert.Equal(t, 3, repo.LastFilter.Limit)
	assert.Equal(t, 2, repo.LastFilter.Offset)
	require.Len(t, result.Items, 2)
	assert.True(t, result.HasMore, "rows beyond the second page must report a next page")
}

func TestListPublished_RequestsExtraRowForNextPage(t *testing.T) {
	tests := []struct {
		name       string
		page       int
		limit      int
		wantLimit  int
		wantOffset int
	}{
		{"first page", 1, 10, 11, 0},
		{"second page", 2, 5, 6, 5},
		{"clamped limit", 2, 100000, MaxPageLimit + 1, MaxPageLimit},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newTestService()

			result, err := svc.ListPublished(context.Background(), tt.page, tt.limit, "", "")

			require.NoError(t, err)
			assert.Equal(t, tt.wantLimit, repo.LastPublishedFilter.Limit,
				"the repository must receive one extra row to detect a next page")
			assert.Equal(t, tt.wantOffset, repo.LastPublishedFilter.Offset)
			assert.False(t, result.HasMore, "an empty repository has no next page")
		})
	}
}

func TestListPublished_TrimsExtraRowAndSetsHasMore(t *testing.T) {
	svc, _ := newTestService()
	ctx := context.Background()

	createPublished(t, svc, "First published")
	createPublished(t, svc, "Second published")
	createPublished(t, svc, "Third published")

	result, err := svc.ListPublished(ctx, 1, 2, "", "")

	require.NoError(t, err)
	require.Len(t, result.Items, 2, "the extra probe row must be trimmed from the result")
	assert.True(t, result.HasMore, "three published rows with limit 2 must report a next page")
	assert.Equal(t, 1, result.Page)
	assert.Equal(t, 2, result.Limit)
}

func TestListPublished_HasMoreFalseWhenFittingInLimit(t *testing.T) {
	svc, _ := newTestService()
	ctx := context.Background()

	createPublished(t, svc, "Only published")

	result, err := svc.ListPublished(ctx, 1, 2, "", "")

	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	assert.False(t, result.HasMore)
}

func TestSearchPublished_AlwaysHasMoreFalse(t *testing.T) {
	repo := &searchFakeRepo{}
	svc := newSearchTestService(repo)
	ctx := context.Background()

	for _, title := range []string{"Уряд один", "Уряд два", "Уряд три"} {
		repo.items = append(repo.items, &models.News{Title: title, Status: models.StatusPublished})
	}

	result, err := svc.SearchPublished(ctx, "уряд", "", 2)

	require.NoError(t, err)
	assert.False(t, result.HasMore, "search is a single suggestion page and never reports a next page")
}

// --- Slug: set by the editor, derived from the title by default, old slugs redirect ---
// An empty slug derives one from the title (create) or keeps the current one (update).

func TestCreate_DefaultSlugFromTitleDropsDigits(t *testing.T) {
	svc, _ := newTestService()
	input := validInput()
	input.Title = "Бюджет 2026 ухвалено"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, "biudzhet-ukhvaleno", created.Slug)
}

func TestCreate_ExplicitSlugIsUsed(t *testing.T) {
	svc, repo := newTestService()
	input := validInput()
	input.Slug = "  novyi-biudzhet  "

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, "novyi-biudzhet", created.Slug)
	assert.Equal(t, "novyi-biudzhet", repo.Items[created.ID].Slug)
}

func TestCreate_TitleWithoutLettersNeedsExplicitSlug(t *testing.T) {
	svc, _ := newTestService()
	input := validInput()
	input.Title = "2026"

	_, err := svc.Create(context.Background(), input)
	requireValidationField(t, err, "title")

	input.Slug = "rik"
	created, err := svc.Create(context.Background(), input)
	require.NoError(t, err, "an explicit slug makes a title without letters acceptable")
	assert.Equal(t, "rik", created.Slug)
}

func TestCreate_InvalidSlugIsFieldError(t *testing.T) {
	tests := []struct {
		name string
		slug string
	}{
		{name: "digits", slug: "biudzhet-2026"},
		{name: "uppercase", slug: "Biudzhet"},
		{name: "query characters", slug: "biudzhet?a=b"},
		{name: "double dash", slug: "novyi--biudzhet"},
		{name: "leading dash", slug: "-biudzhet"},
		{name: "trailing dash", slug: "biudzhet-"},
		{name: "cyrillic", slug: "бюджет"},
		{name: "underscore", slug: "novyi_biudzhet"},
		{name: "inner space", slug: "novyi biudzhet"},
		{name: "slash", slug: "novyi/biudzhet"},
		{name: "too long", slug: strings.Repeat("a", MaxSlugLen+1)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newTestService()
			input := validInput()
			input.Slug = tt.slug

			created, err := svc.Create(context.Background(), input)

			requireValidationField(t, err, "slug")
			assert.Nil(t, created)
			assert.Zero(t, repo.CreateCalls)
		})
	}
}

func TestCreate_LongestValidSlugIsAccepted(t *testing.T) {
	svc, _ := newTestService()
	input := validInput()
	input.Slug = strings.Repeat("a", MaxSlugLen)

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Len(t, created.Slug, MaxSlugLen)
}

func TestCreate_TakenSlugIsFieldError(t *testing.T) {
	tests := []struct {
		name  string
		slug  string
		stage func(repo *testsupport.StubRepo)
	}{
		{
			name: "explicit slug of another article",
			slug: "zainiatyi",
			stage: func(repo *testsupport.StubRepo) {
				seedSlugArticle(repo, "zainiatyi", "Інша стаття")
			},
		},
		{
			name: "default slug of another article",
			stage: func(repo *testsupport.StubRepo) {
				seedSlugArticle(repo, "uriad-skhvalyv-novyi-biudzhet", "Інша стаття")
			},
		},
		{
			name: "old slug of another article",
			slug: "staryi",
			stage: func(repo *testsupport.StubRepo) {
				other := seedSlugArticle(repo, "novyi", "Інша стаття")
				repo.SlugHistory["staryi"] = other.ID
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newTestService()
			tt.stage(repo)
			before := len(repo.Items)
			input := validInput()
			input.Slug = tt.slug

			created, err := svc.Create(context.Background(), input)

			requireValidationField(t, err, "slug")
			assert.Nil(t, created)
			assert.Zero(t, repo.CreateCalls, "a taken slug must be rejected before the row is written")
			assert.Len(t, repo.Items, before)
		})
	}
}

func TestCreate_SlugTakenConcurrentlyIsFieldError(t *testing.T) {
	svc, repo := newTestService()
	repo.Conflicts["uriad-skhvalyv-novyi-biudzhet"] = true

	created, err := svc.Create(context.Background(), validInput())

	requireValidationField(t, err, "slug")
	assert.Nil(t, created)
	assert.Equal(t, 1, repo.CreateCalls, "no suffixed retry: the editor picks another slug")
	assert.Empty(t, repo.Items)
}

func TestUpdate_NewSlugIsSavedAndOldSlugRedirects(t *testing.T) {
	svc, repo := newTestService()
	ctx := context.Background()
	input := validInput()
	input.Status = models.StatusPublished
	input.MetaDescription = "Опис для пошуку"
	created, err := svc.Create(ctx, input)
	require.NoError(t, err)
	oldSlug := created.Slug

	input.Slug = "biudzhet-ukhvalyly"
	updated, err := svc.Update(ctx, oldSlug, input)

	require.NoError(t, err)
	assert.Equal(t, "biudzhet-ukhvalyly", updated.Slug)
	assert.Equal(t, "biudzhet-ukhvalyly", repo.Items[created.ID].Slug)
	assert.Equal(t, created.ID, repo.SlugHistory[oldSlug], "the replaced slug must be kept in history")

	public, err := svc.GetPublishedBySlug(ctx, oldSlug, "")
	require.NoError(t, err, "the old link must still open the article")
	assert.Equal(t, created.ID, public.ID)
	assert.Equal(t, "biudzhet-ukhvalyly", public.Slug, "the response carries the current slug")
}

func TestUpdate_SameSlugWithDigitsIsKept(t *testing.T) {
	svc, repo := newTestService()
	existing := seedSlugArticle(repo, "biudzhet-2026", "Бюджет")
	input := validInput()
	input.Slug = "biudzhet-2026"

	updated, err := svc.Update(context.Background(), "biudzhet-2026", input)

	require.NoError(t, err, "an unchanged legacy slug is not revalidated")
	assert.Equal(t, "biudzhet-2026", updated.Slug)
	assert.Equal(t, "biudzhet-2026", repo.Items[existing.ID].Slug)
	assert.Empty(t, repo.SlugHistory)
}

func TestUpdate_InvalidNewSlugIsFieldError(t *testing.T) {
	svc, repo := newTestService()
	existing := seedSlugArticle(repo, "biudzhet", "Бюджет")
	input := validInput()
	input.Slug = "biudzhet-2027"

	updated, err := svc.Update(context.Background(), "biudzhet", input)

	requireValidationField(t, err, "slug")
	assert.Nil(t, updated)
	assert.Equal(t, "biudzhet", repo.Items[existing.ID].Slug)
}

func TestUpdate_TakenSlugIsFieldError(t *testing.T) {
	tests := []struct {
		name  string
		stage func(repo *testsupport.StubRepo)
	}{
		{
			name: "current slug of another article",
			stage: func(repo *testsupport.StubRepo) {
				seedSlugArticle(repo, "zainiatyi", "Інша стаття")
			},
		},
		{
			name: "old slug of another article",
			stage: func(repo *testsupport.StubRepo) {
				other := seedSlugArticle(repo, "inshyi", "Інша стаття")
				repo.SlugHistory["zainiatyi"] = other.ID
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
			svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)
			existing := seedSlugArticle(repo.StubRepo, "biudzhet", "Бюджет")
			tt.stage(repo.StubRepo)
			input := validInput()
			input.Slug = "zainiatyi"

			updated, err := svc.Update(context.Background(), "biudzhet", input)

			requireValidationField(t, err, "slug")
			assert.Nil(t, updated)
			assert.Zero(t, repo.updateCalls)
			assert.Equal(t, "biudzhet", repo.Items[existing.ID].Slug)
		})
	}
}

func TestUpdate_SlugTakenConcurrentlyIsFieldError(t *testing.T) {
	svc, repo := newTestService()
	seedSlugArticle(repo, "biudzhet", "Бюджет")
	repo.UpdateErr = fmt.Errorf("news_slug_key: %w", errs.ErrConflict)
	input := validInput()
	input.Slug = "novyi-biudzhet"

	updated, err := svc.Update(context.Background(), "biudzhet", input)

	requireValidationField(t, err, "slug")
	assert.Nil(t, updated)
}

func TestUpdate_OwnOldSlugCanBeReused(t *testing.T) {
	svc, repo := newTestService()
	ctx := context.Background()
	existing := seedSlugArticle(repo, "pershyi", "Бюджет")
	input := validInput()

	input.Slug = "druhyi"
	_, err := svc.Update(ctx, "pershyi", input)
	require.NoError(t, err)

	input.Slug = "pershyi"
	updated, err := svc.Update(ctx, "druhyi", input)

	require.NoError(t, err, "an article may take back its own old slug")
	assert.Equal(t, "pershyi", updated.Slug)
	assert.Equal(t, existing.ID, repo.SlugHistory["druhyi"])
	_, stillOld := repo.SlugHistory["pershyi"]
	assert.False(t, stillOld, "the current slug must leave the history")
}

func TestCheckSEO_ReportsTakenSlug(t *testing.T) {
	svc, repo := newTestService()
	ctx := context.Background()
	seedSlugArticle(repo, "zainiatyi", "Інша стаття")
	other := seedSlugArticle(repo, "inshyi", "Ще одна")
	repo.SlugHistory["staryi"] = other.ID
	own := seedSlugArticle(repo, "vlasnyi", "Своя стаття")
	repo.SlugHistory["vlasnyi-staryi"] = own.ID

	tests := []struct {
		name    string
		slug    string
		newSlug string
		taken   bool
	}{
		{name: "current slug of another article", newSlug: "zainiatyi", taken: true},
		{name: "old slug of another article", newSlug: "staryi", taken: true},
		{name: "free slug", newSlug: "vilnyi"},
		{name: "own current slug", slug: "vlasnyi", newSlug: "vlasnyi"},
		{name: "own old slug", slug: "vlasnyi", newSlug: "vlasnyi-staryi"},
		{name: "no slug asked"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			duplicates, err := svc.CheckSEO(ctx, "", "", tt.slug, tt.newSlug)

			require.NoError(t, err)
			assert.Equal(t, tt.taken, duplicates.Slug)
		})
	}
}

func TestUpdate_KeepsSlugWhenTitleChanges(t *testing.T) {
	svc, repo := newTestService()
	ctx := context.Background()

	created, err := svc.Create(ctx, validInput())
	require.NoError(t, err)
	originalSlug := created.Slug

	update := validInput()
	update.Title = "Цілком інший заголовок"

	updated, err := svc.Update(ctx, originalSlug, update)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, originalSlug, updated.Slug,
		"an empty slug keeps the current one and must not follow a title change")
	assert.Equal(t, "Цілком інший заголовок", updated.Title)
	stored, err := repo.GetBySlug(ctx, originalSlug)
	require.NoError(t, err, "the article must stay reachable under its original slug")
	assert.Equal(t, originalSlug, stored.Slug)
}

func TestUpdate_SuffixedSlugRemainsStable(t *testing.T) {
	svc, repo := newTestService()
	ctx := context.Background()

	seedSlugArticle(repo, "foo", "Foo")
	existing := seedSlugArticle(repo, "foo-2", "Foo")

	update := validInput()
	update.Title = "Foo revised"

	updated, err := svc.Update(ctx, "foo-2", update)

	require.NoError(t, err,
		"updating an article whose slug carries a numeric suffix must succeed while foo exists")
	require.NotNil(t, updated)
	assert.Equal(t, "foo-2", updated.Slug,
		"a suffixed slug must be kept, not renamed or rejected as a conflict")
	assert.Equal(t, "Foo revised", updated.Title)
	assert.Equal(t, "foo-2", repo.Items[existing.ID].Slug)
}

// --- Logging: what is logged and what stays quiet ---
// Expected misses stay quiet; infra failures log with function context.

func TestGetBySlug_MissingEmitsNoErrorLog(t *testing.T) {
	repo := testsupport.NewStubRepo()
	handler := &captureHandler{}
	svc := loggingService(repo, handler)

	_, err := svc.GetBySlug(context.Background(), "missing-article")

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
	assert.Zero(t, countErrorRecords(handler),
		"a missing article is an expected outcome and must not be logged as an error")
}

func TestGetBySlug_InfraFailureStillLogs(t *testing.T) {
	cause := errors.New("db is down")
	repo := testsupport.NewStubRepo()
	repo.GetErr = cause
	handler := &captureHandler{}
	svc := loggingService(repo, handler)

	_, err := svc.GetBySlug(context.Background(), "any-article")

	require.Error(t, err)
	assert.True(t, errors.Is(err, cause), "the repository cause must be preserved, got %v", err)
	assert.True(t, handler.hasFC("newsService_GetBySlug"),
		"an infrastructure failure must still be logged with its function context")
}

func TestGetPublishedBySlug_MissingEmitsNoErrorLog(t *testing.T) {
	repo := testsupport.NewStubRepo()
	handler := &captureHandler{}
	svc := loggingService(repo, handler)

	_, err := svc.GetPublishedBySlug(context.Background(), "missing-article", "")

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
	assert.Zero(t, countErrorRecords(handler),
		"a missing published article is an expected outcome and must not be logged as an error")
}

func TestGetPublishedBySlug_DraftEmitsNoErrorLog(t *testing.T) {
	repo := testsupport.NewStubRepo()
	handler := &captureHandler{}
	svc := loggingService(repo, handler)

	draft, err := svc.Create(context.Background(), validInput())
	require.NoError(t, err)

	_, err = svc.GetPublishedBySlug(context.Background(), draft.Slug, "")

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
	assert.Zero(t, countErrorRecords(handler),
		"a draft behind the public endpoint is an expected outcome and must not be logged as an error")
}

func TestUpdate_MissingEmitsNoErrorLog(t *testing.T) {
	repo := testsupport.NewStubRepo()
	handler := &captureHandler{}
	svc := loggingService(repo, handler)

	_, err := svc.Update(context.Background(), "missing-article", validInput())

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
	assert.Zero(t, countErrorRecords(handler),
		"updating a missing article is an expected outcome and must not be logged as an error")
}

func TestDelete_MissingEmitsNoErrorLog(t *testing.T) {
	repo := testsupport.NewStubRepo()
	handler := &captureHandler{}
	svc := loggingService(repo, handler)

	err := svc.Delete(context.Background(), "missing-article")

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
	assert.Zero(t, countErrorRecords(handler),
		"deleting a missing article is an expected outcome and must not be logged as an error")
}

func TestCreate_ValidationFailureEmitsNoErrorLog(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(input *NewsInput)
	}{
		{"empty title", func(in *NewsInput) { in.Title = "" }},
		{"unknown category", func(in *NewsInput) { in.Category = "Фантастика" }},
		{"published without text", func(in *NewsInput) {
			in.Status = "published"
			in.Text = ""
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			handler := &captureHandler{}
			svc := loggingService(repo, handler)
			input := validInput()
			tt.mutate(&input)

			_, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Zero(t, countErrorRecords(handler),
				"a validation failure is an expected outcome and must not be logged as an error")
		})
	}
}

func TestUpdate_ValidationFailureEmitsNoErrorLog(t *testing.T) {
	repo := testsupport.NewStubRepo()
	handler := &captureHandler{}
	svc := loggingService(repo, handler)
	ctx := context.Background()

	created, err := svc.Create(ctx, validInput())
	require.NoError(t, err)
	require.Zero(t, countErrorRecords(handler))

	update := validInput()
	update.Title = ""

	_, err = svc.Update(ctx, created.Slug, update)

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Zero(t, countErrorRecords(handler),
		"a validation failure is an expected outcome and must not be logged as an error")
}

func TestCreate_SlugConflictEmitsNoErrorLog(t *testing.T) {
	repo := testsupport.NewStubRepo()
	handler := &captureHandler{}
	svc := loggingService(repo, handler)
	seedSlugArticle(repo, "uriad-skhvalyv-novyi-biudzhet", "Інша стаття")

	_, err := svc.Create(context.Background(), validInput())

	requireValidationField(t, err, "slug")
	assert.Zero(t, countErrorRecords(handler),
		"a taken slug is an expected outcome and must not be logged as an error")
}

// --- Covers: uploaded files, pasted links, R2 keys and cleanup ---
// Covers uploads, pasted URLs, R2 keys and orphan cleanup on failure.

func TestService_Create_CoverKeyUniquePerUpload(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/first.jpg"}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "cover.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], created.Slug, "jpg",
		"every upload must use a fresh unique key, never covers/<slug>.<ext>")
}

func TestService_CoverKeys_DifferAcrossUploads(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/rotated.jpg"}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "first.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}
	created, err := svc.Create(ctx, input)
	require.NoError(t, err)
	require.Len(t, storage.uploadKeys, 1)

	update := validInput()
	update.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "second.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}
	updated, err := svc.Update(ctx, created.Slug, update)
	require.NoError(t, err)
	require.NotNil(t, updated)
	require.Len(t, storage.uploadKeys, 2)

	assertCoverKey(t, storage.uploadKeys[0], created.Slug, "jpg")
	assertCoverKey(t, storage.uploadKeys[1], updated.Slug, "jpg")
	assert.NotEqual(t, storage.uploadKeys[0], storage.uploadKeys[1],
		"two uploads for the same article must produce different keys")
}

func TestService_Create_FetchedCoverKeyUniquePerUpload(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/fetched.jpg"}
	repo := testsupport.NewStubRepo()
	fetcher := &fakeFetcher{data: fetchTestPNG, mime: "image/png"}
	svc := newCoverTestServiceWithFetcher(repo, storage, fetcher)

	input := validInput()
	input.CoverURL = "https://pics.example/pasted-cover"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], created.Slug, "png",
		"a fetched pasted URL must be stored under a unique key")
	assert.Equal(t, fetchTestPNG, storage.uploadBody)
}

func TestService_Update_FailedRepoDeletesOnlyNewKey(t *testing.T) {
	const oldKey = "covers/cleanup-article-aaaaaaaa.jpg"
	storage := &fakeImageStorage{echoBase: coverTestPublicBaseURL}
	repo := testsupport.NewStubRepo()
	existing := seedCoverArticle(repo, "cleanup-article", coverTestPublicBaseURL+"/"+oldKey)
	svc := newCoverTestService(repo, storage)

	repo.UpdateErr = assert.AnError

	input := validInput()
	input.Title = "cleanup-article"
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "replacement.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	updated, err := svc.Update(context.Background(), existing.Slug, input)

	require.Error(t, err, "a failed repository update must fail the cover rotation")
	assert.Nil(t, updated)
	require.Len(t, storage.uploadKeys, 1, "the replacement cover must be uploaded before the update")
	newKey := storage.uploadKeys[0]
	assertCoverKey(t, newKey, existing.Slug, "jpg")
	require.Len(t, storage.deleteKeys, 1,
		"only the newly uploaded object may be cleaned up after a failed update")
	assert.Equal(t, newKey, storage.deleteKeys[0])
	assert.NotContains(t, storage.deleteKeys, oldKey,
		"the existing cover must never be deleted when the update fails")
	assert.Equal(t, coverTestPublicBaseURL+"/"+oldKey, repo.Items[existing.ID].CoverURL,
		"the stored article must keep its previous cover after a failed update")
}

func TestService_Update_SuccessDeletesOldOwnedKey(t *testing.T) {
	const oldKey = "covers/legacy-article-aaaaaaaa.jpg"
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/legacy-article-new.jpg"}
	repo := testsupport.NewStubRepo()
	existing := seedCoverArticle(repo, "legacy-article", coverTestPublicBaseURL+"/"+oldKey)
	svc := newCoverTestService(repo, storage)

	input := validInput()
	input.Title = "legacy-article"
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "replacement.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	updated, err := svc.Update(context.Background(), existing.Slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], existing.Slug, "jpg")
	assert.Equal(t, []string{oldKey}, storage.deleteKeys,
		"after a successful update the old owned cover must be deleted")
	assert.Equal(t, storage.uploadURL, updated.CoverURL)
}

func TestService_Create_CoverBytesMismatchFailsBeforeWrite(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		body     []byte
	}{
		{"png bytes named jpg", "x.jpg", fetchTestPNG},
		{"jpeg bytes named png", "x.png", fetchTestJPEG},
		{"plain text named png", "x.png", []byte("hello")},
		{"plain text named jpg", "x.jpg", []byte("hello")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/mismatch.jpg"}
			repo := testsupport.NewStubRepo()
			handler := &captureHandler{}
			svc := coverValidationService(repo, storage, handler)

			input := validInput()
			input.Cover = &CoverUpload{
				Body:        bytes.NewReader(tt.body),
				Filename:    tt.filename,
				ContentType: "image/jpeg",
				Size:        int64(len(tt.body)),
			}

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			var validationErr *errs.ValidationError
			require.True(t, errors.As(err, &validationErr),
				"a cover whose bytes do not match its extension must be a ValidationError, got %v", err)
			assert.Equal(t, "cover", validationErr.Field)
			assert.Zero(t, repo.CreateCalls, "a mismatched cover must be rejected before any repository write")
			assert.Empty(t, storage.uploadKeys, "a mismatched cover must never be uploaded")
			assert.Empty(t, repo.Items)
			assert.Zero(t, countErrorRecords(handler),
				"a cover validation failure must not emit an error-level log record")
		})
	}
}

func TestService_Update_CoverBytesMismatchFailsBeforeWrite(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/mismatch.jpg"}
	repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
	handler := &captureHandler{}
	svc := coverValidationService(repo.StubRepo, storage, handler)
	ctx := context.Background()

	existing, err := svc.Create(ctx, validInput())
	require.NoError(t, err)
	require.Zero(t, repo.updateCalls)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestPNG)),
		Filename:    "x.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestPNG)),
	}

	updated, err := svc.Update(ctx, existing.Slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	var validationErr *errs.ValidationError
	require.True(t, errors.As(err, &validationErr),
		"a cover whose bytes do not match its extension must be a ValidationError, got %v", err)
	assert.Equal(t, "cover", validationErr.Field)
	assert.Zero(t, repo.updateCalls, "a mismatched cover must be rejected before any repository write")
	assert.Empty(t, storage.uploadKeys, "a mismatched cover must never be uploaded")
	assert.Zero(t, countErrorRecords(handler),
		"a cover validation failure must not emit an error-level log record")
}

func TestService_Create_OversizedCoverFailsBeforeWrite(t *testing.T) {
	const oversized = (10 << 20) + 1

	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/huge.jpg"}
	repo := testsupport.NewStubRepo()
	handler := &captureHandler{}
	svc := coverValidationService(repo, storage, handler)

	body := make([]byte, oversized)
	copy(body, fetchTestJPEG)
	input := validInput()
	input.Cover = &CoverUpload{
		Body:        bytes.NewReader(body),
		Filename:    "huge.jpg",
		ContentType: "image/jpeg",
		Size:        oversized,
	}

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrPayloadTooLarge),
		"a cover larger than 10 MB must surface ErrPayloadTooLarge, got %v", err)
	assert.Zero(t, repo.CreateCalls, "an oversized cover must be rejected before any repository write")
	assert.Empty(t, storage.uploadKeys, "an oversized cover must never be uploaded")
	assert.Empty(t, repo.Items)
	assert.Zero(t, countErrorRecords(handler),
		"an oversized cover must not emit an error-level log record")
}

func TestService_Update_OversizedCoverFailsBeforeWrite(t *testing.T) {
	const oversized = (10 << 20) + 1

	storage := &fakeImageStorage{}
	repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
	handler := &captureHandler{}
	svc := coverValidationService(repo.StubRepo, storage, handler)
	ctx := context.Background()

	existing, err := svc.Create(ctx, validInput())
	require.NoError(t, err)
	require.Zero(t, repo.updateCalls)

	body := make([]byte, oversized)
	copy(body, fetchTestPNG)
	input := validInput()
	input.Cover = &CoverUpload{
		Body:        bytes.NewReader(body),
		Filename:    "huge.png",
		ContentType: "image/png",
		Size:        oversized,
	}

	updated, err := svc.Update(ctx, existing.Slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrPayloadTooLarge),
		"a cover larger than 10 MB must surface ErrPayloadTooLarge, got %v", err)
	assert.Zero(t, repo.updateCalls, "an oversized cover must be rejected before any repository write")
	assert.Empty(t, storage.uploadKeys, "an oversized cover must never be uploaded")
	assert.Zero(t, countErrorRecords(handler),
		"an oversized cover must not emit an error-level log record")
}

func TestService_Create_UploadFailureRemovesRowAndFails(t *testing.T) {
	storage := &fakeImageStorage{uploadErr: errors.New("r2 down")}
	repo := testsupport.NewStubRepo()
	handler := &captureHandler{}
	svc := coverValidationService(repo, storage, handler)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        bytes.NewReader(fetchTestJPEG),
		Filename:    "cover.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err, "an upload failure after the row was inserted must fail the create")
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"an upload failure must surface ErrServiceUnavailable, got %v", err)
	assert.Empty(t, repo.Items, "the created row must be removed when the upload fails")
}

func TestService_Create_CoverURLSaveFailureRemovesRowAndObject(t *testing.T) {
	storage := &fakeImageStorage{echoBase: coverTestPublicBaseURL}
	inner := testsupport.NewStubRepo()
	handler := &captureHandler{}
	svc := coverValidationService(inner, storage, handler)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        bytes.NewReader(fetchTestJPEG),
		Filename:    "cover.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}
	inner.UpdateErr = errors.New("database is down")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err, "a failed cover URL save must fail the create")
	assert.Nil(t, created)
	require.Len(t, storage.uploadKeys, 1, "the cover upload must be attempted once")
	assert.Equal(t, storage.uploadKeys, storage.deleteKeys,
		"the uploaded object must be deleted when saving its URL fails")
	assert.Empty(t, inner.Items, "the created row must be removed when saving its URL fails")
}

func TestService_Create_UploadsCoverByRequestedSlug(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: "https://cdn.example.com/covers/uploaded.jpg"}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)

	input := validInput()
	input.Slug = "kit-na-oblozhtsi"
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "Cat.JPG",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	assert.Equal(t, "kit-na-oblozhtsi", created.Slug)
	assert.Equal(t, 1, repo.CreateCalls)
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], "kit-na-oblozhtsi", "jpg",
		"the cover key must use the requested slug, a unique suffix and a lowercased extension")
	assert.Equal(t, "image/jpeg", storage.uploadTypes[0])
	assert.Equal(t, fetchTestJPEG, storage.uploadBody, "the upload must receive the cover body")
	assert.Equal(t, storage.uploadURL, created.CoverURL)
	assert.Equal(t, storage.uploadURL, repo.Items[created.ID].CoverURL,
		"the uploaded cover URL must be persisted on the article")
}

func TestService_Create_InvalidCoverExtFails(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        strings.NewReader("payload"),
		Filename:    "evil.exe",
		ContentType: "image/jpeg",
		Size:        int64(len("payload")),
	}

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Zero(t, repo.CreateCalls,
		"an invalid cover extension must be rejected before any repository write")
	assert.Empty(t, storage.uploadKeys)
}

func TestService_Update_NewCoverReplacesOldKey(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/old-news.webp"}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	seed := validInput()
	seed.Title = "old-news"
	seed.CoverURL = coverTestPublicBaseURL + "/covers/old-news.png"
	existing, err := svc.Create(ctx, seed)
	require.NoError(t, err)
	require.Equal(t, "old-news", existing.Slug)
	require.Empty(t, storage.uploadKeys, "creating without a cover must not upload")

	update := seed
	update.Cover = &CoverUpload{
		Body:        strings.NewReader(string(coverTestWEBP)),
		Filename:    "new.webp",
		ContentType: "image/webp",
		Size:        int64(len(coverTestWEBP)),
	}

	updated, err := svc.Update(ctx, existing.Slug, update)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], "old-news", "webp")
	assert.Equal(t, storage.uploadURL, updated.CoverURL)
	assert.Equal(t, storage.uploadURL, repo.Items[updated.ID].CoverURL,
		"the new cover URL must be persisted")
	assert.Equal(t, []string{"covers/old-news.png"}, storage.deleteKeys,
		"the replaced cover must be removed from our bucket")
}

func TestService_Delete_RemovesCoverBestEffort(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	seed := validInput()
	seed.CoverURL = coverTestPublicBaseURL + "/covers/pic.jpg"
	created, err := svc.Create(ctx, seed)
	require.NoError(t, err)

	storage.deleteErr = errors.New("storage is down")

	err = svc.Delete(ctx, created.Slug)

	require.NoError(t, err, "a cover cleanup failure must not fail the article deletion")
	assert.Equal(t, 1, repo.deleteCalls, "the article must be deleted from the repository")
	assert.Equal(t, []string{"covers/pic.jpg"}, storage.deleteKeys)
	assert.NotContains(t, repo.Items, created.ID)
}

func TestService_Delete_ExternalURLSkipped(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	seed := validInput()
	seed.CoverURL = "https://other.example/pic.jpg"
	created, err := svc.Create(ctx, seed)
	require.NoError(t, err)

	err = svc.Delete(ctx, created.Slug)

	require.NoError(t, err)
	assert.Empty(t, storage.deleteKeys,
		"a cover outside our bucket must not be deleted")
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, created.ID)
}

func TestService_Create_UploadFailureRemovesRow(t *testing.T) {
	storage := &fakeImageStorage{uploadErr: errors.New("storage is down")}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newCoverTestService(repo, storage)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "cover.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err, "a failed cover upload must fail the create after the row was inserted")
	assert.Nil(t, created, "no article may be returned without its cover")
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a failed cover upload must surface ErrServiceUnavailable, got %v", err)
	require.Len(t, repo.createIDs, 1, "the row must have been inserted before the upload")
	assert.Equal(t, 1, repo.deleteCalls, "the inserted row must be removed")
	assert.Empty(t, repo.Items, "no orphan row may survive a failed cover upload")
	require.Len(t, storage.uploadKeys, 1, "the cover upload must be attempted once")
	assertCoverKey(t, storage.uploadKeys[0], slugify(input.Title), "jpg")
}

func TestService_Create_URLSaveFailureRemovesRowAndObject(t *testing.T) {
	storage := &fakeImageStorage{echoBase: coverTestPublicBaseURL}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newCoverTestService(repo, storage)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "cover.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	repo.UpdateErr = errors.New("database is down")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err, "a failed cover URL save must fail the create")
	assert.Nil(t, created, "no article may be returned when its cover URL was not saved")
	require.Len(t, repo.createIDs, 1, "the row must have been inserted before the upload")
	require.Len(t, storage.uploadKeys, 1)
	uploadedKey := storage.uploadKeys[0]
	assertCoverKey(t, uploadedKey, slugify(input.Title), "jpg")
	assert.Equal(t, []string{uploadedKey}, storage.deleteKeys,
		"the object uploaded for the failed URL save must be deleted")
	assert.Equal(t, 1, repo.deleteCalls, "the inserted row must be removed")
	assert.Empty(t, repo.Items, "no orphan row may survive a failed cover URL save")
}

func TestService_Update_UploadFailureWritesNothing(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	existing, err := svc.Create(ctx, validInput())
	require.NoError(t, err)
	require.Zero(t, repo.updateCalls, "creating without a cover must not update")

	storage.uploadErr = errors.New("storage is down")

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestPNG)),
		Filename:    "cover.png",
		ContentType: "image/png",
		Size:        int64(len(fetchTestPNG)),
	}

	updated, err := svc.Update(ctx, existing.Slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.Zero(t, repo.updateCalls,
		"a failed upload must abort the update before the repository is written")
}

func TestService_Update_RepoFailureCleansObject(t *testing.T) {
	storage := &fakeImageStorage{echoBase: coverTestPublicBaseURL}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	seed := validInput()
	seed.Title = "cleanup-article"
	seed.CoverURL = coverTestPublicBaseURL + "/covers/cleanup-article.webp"
	existing, err := svc.Create(ctx, seed)
	require.NoError(t, err)

	repo.UpdateErr = errors.New("database is down")

	input := seed
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestPNG)),
		Filename:    "new.png",
		ContentType: "image/png",
		Size:        int64(len(fetchTestPNG)),
	}

	updated, err := svc.Update(ctx, existing.Slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	require.Len(t, storage.uploadKeys, 1, "the replacement cover must be uploaded before the update")
	assertCoverKey(t, storage.uploadKeys[0], "cleanup-article", "png")
	require.Len(t, storage.deleteKeys, 1,
		"only the object uploaded for the failed update may be cleaned up")
	assertCoverKey(t, storage.deleteKeys[0], "cleanup-article", "png")
	assert.Equal(t, storage.uploadKeys[0], storage.deleteKeys[0],
		"only the freshly uploaded object is cleaned up")
	for _, key := range storage.deleteKeys {
		assert.NotContains(t, key, "cleanup-article.webp",
			"the existing cover must survive a failed update")
	}
	assert.Equal(t, existing.CoverURL, repo.Items[existing.ID].CoverURL,
		"the stored article must keep its previous cover after a failed update")
}

func TestService_Update_PreservesImageURLWithoutCover(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	seed := validInput()
	seed.Title = "legacy-cover"
	seed.CoverURL = coverTestPublicBaseURL + "/covers/legacy-cover.png"
	existing, err := svc.Create(ctx, seed)
	require.NoError(t, err)

	input := validInput()
	input.Title = "legacy-cover"
	input.CoverURL = ""

	updated, err := svc.Update(ctx, existing.Slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, existing.CoverURL, updated.CoverURL,
		"an update without a new cover must keep the existing image URL")
	assert.Empty(t, storage.uploadKeys, "no cover upload may happen without a cover")
	assert.Empty(t, storage.deleteKeys, "an untouched cover must not be deleted")
}

func TestService_Create_FetchesExternalURLToR2(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/fetched.jpg"}
	repo := testsupport.NewStubRepo()
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	svc := newCoverTestServiceWithFetcher(repo, storage, fetcher)

	input := validInput()
	input.CoverURL = "https://pics.example/image"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, fetcher.calls, 1, "the external cover must be fetched exactly once")
	assert.Equal(t, "https://pics.example/image", fetcher.calls[0])
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], slugify(input.Title), "jpg",
		"the fetched JPEG must be stored under the slug-derived key")
	assert.Equal(t, fetchTestJPEG, storage.uploadBody, "the fetched bytes must be uploaded")
	assert.Equal(t, storage.uploadURL, created.CoverURL,
		"the external URL must be replaced by the stored object URL")
	assert.Equal(t, storage.uploadURL, repo.Items[created.ID].CoverURL,
		"the stored cover URL must be persisted on the article")
}

func TestService_Create_FetchFailureWritesNothing(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := testsupport.NewStubRepo()
	fetcher := &fakeFetcher{err: errors.New("fetch failed")}
	svc := newCoverTestServiceWithFetcher(repo, storage, fetcher)

	input := validInput()
	input.CoverURL = "https://pics.example/image"

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.Zero(t, repo.CreateCalls,
		"a failed fetch must abort before any repository write")
	assert.Empty(t, storage.uploadKeys)
}

func TestService_Create_OwnURLNotRefetched(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := testsupport.NewStubRepo()
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	svc := newCoverTestServiceWithFetcher(repo, storage, fetcher)

	ownedURL := coverTestPublicBaseURL + "/covers/x.jpg"
	input := validInput()
	input.CoverURL = ownedURL

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	assert.Empty(t, fetcher.calls, "a URL under our own bucket must not be refetched")
	assert.Empty(t, storage.uploadKeys, "no upload may happen without a new cover")
	assert.Equal(t, ownedURL, created.CoverURL, "the owned URL must be kept as-is")
}

func TestService_Create_LegacyHotlinkWithoutFetcher(t *testing.T) {
	svc, repo := newTestService()

	input := validInput()
	input.CoverURL = "https://pics.example/image"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	assert.Equal(t, "https://pics.example/image", created.CoverURL,
		"without a fetcher an external URL must be stored as-is")
	assert.Equal(t, 1, repo.CreateCalls)
}

func TestService_Update_PastedURLReplacesCover(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/old-news.png"}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	seed := validInput()
	seed.Title = "old-news"
	seed.CoverURL = coverTestPublicBaseURL + "/covers/old.jpg"
	existing, err := svc.Create(ctx, seed)
	require.NoError(t, err)
	require.Empty(t, storage.uploadKeys)

	fetcher := &fakeFetcher{data: fetchTestPNG, mime: "image/png"}
	svc = newCoverTestServiceWithFetcher(repo, storage, fetcher)

	update := seed
	update.CoverURL = "https://pics.example/new-cover"
	updated, err := svc.Update(ctx, existing.Slug, update)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.Len(t, fetcher.calls, 1)
	assert.Equal(t, "https://pics.example/new-cover", fetcher.calls[0])
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], "old-news", "png",
		"the pasted PNG must be stored under the article slug")
	assert.Equal(t, storage.uploadURL, updated.CoverURL,
		"the pasted URL must be replaced by the stored object URL")
	assert.Equal(t, []string{"covers/old.jpg"}, storage.deleteKeys,
		"the replaced cover must be removed from our bucket")
}

func TestService_Create_UnsupportedFetchedTypeFails(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := testsupport.NewStubRepo()
	fetcher := &fakeFetcher{data: fetchTestTIFF, mime: "image/tiff"}
	svc := newCoverTestServiceWithFetcher(repo, storage, fetcher)

	input := validInput()
	input.CoverURL = "https://pics.example/image"

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Zero(t, repo.CreateCalls,
		"an unsupported fetched image type must be rejected before any repository write")
	assert.Empty(t, storage.uploadKeys)
}

func TestService_Delete_NonCoversURLSkipped(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	seed := validInput()
	seed.CoverURL = coverTestPublicBaseURL + "/static/logo.png"
	created, err := svc.Create(ctx, seed)
	require.NoError(t, err)

	err = svc.Delete(ctx, created.Slug)

	require.NoError(t, err)
	assert.Empty(t, storage.deleteKeys,
		"a shared asset on our host must not be deleted")
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, created.ID)
}

func TestService_Update_SameExternalURLSkipsFetch(t *testing.T) {
	tests := []struct {
		name     string
		fetchErr error
	}{
		{"fetcher healthy", nil},
		{"fetcher fails with 403", errors.New("403 Forbidden")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/should-not-upload.jpg"}
			repo := testsupport.NewStubRepo()
			ctx := context.Background()

			externalURL := "https://thumb.wikimedia.org/wikipedia/commons/thumb/cover.jpg"
			seedSvc := newCoverTestService(repo, storage)
			seed := validInput()
			seed.CoverURL = externalURL
			existing, err := seedSvc.Create(ctx, seed)
			require.NoError(t, err)
			require.Equal(t, externalURL, existing.CoverURL,
				"seeding without a fetcher must keep the external URL as-is")
			require.Empty(t, storage.uploadKeys, "seeding without a cover must not upload")

			fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg", err: tt.fetchErr}
			svc := newCoverTestServiceWithFetcher(repo, storage, fetcher)

			update := seed
			updated, err := svc.Update(ctx, existing.Slug, update)

			require.NoError(t, err,
				"resaving an article with an unchanged external cover must succeed even when the remote host fails")
			require.NotNil(t, updated)
			assert.Equal(t, externalURL, updated.CoverURL,
				"the unchanged external cover must be kept as-is")
			assert.Equal(t, externalURL, repo.Items[updated.ID].CoverURL,
				"the stored article must keep its external cover")
			assert.Empty(t, fetcher.calls,
				"an unchanged external cover must not be refetched")
			assert.Empty(t, storage.uploadKeys,
				"an unchanged external cover must not be uploaded")
			assert.Empty(t, storage.deleteKeys,
				"an unchanged external cover must not trigger any deletion")
		})
	}
}

func TestService_Update_NewExternalURLFetchesCover(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/new-cover.png"}
	repo := testsupport.NewStubRepo()
	ctx := context.Background()

	oldExternalURL := "https://thumb.wikimedia.org/wikipedia/commons/thumb/old-cover.jpg"
	seedSvc := newCoverTestService(repo, storage)
	seed := validInput()
	seed.CoverURL = oldExternalURL
	existing, err := seedSvc.Create(ctx, seed)
	require.NoError(t, err)
	require.Equal(t, oldExternalURL, existing.CoverURL,
		"seeding without a fetcher must keep the external URL as-is")
	require.Empty(t, storage.uploadKeys, "seeding without a cover must not upload")

	fetcher := &fakeFetcher{data: fetchTestPNG, mime: "image/png"}
	svc := newCoverTestServiceWithFetcher(repo, storage, fetcher)

	newExternalURL := "https://pics.example/new-cover"
	update := seed
	update.CoverURL = newExternalURL
	updated, err := svc.Update(ctx, existing.Slug, update)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.Len(t, fetcher.calls, 1, "a changed external cover must be fetched exactly once")
	assert.Equal(t, newExternalURL, fetcher.calls[0])
	require.Len(t, storage.uploadKeys, 1, "a changed external cover must be uploaded")
	assertCoverKey(t, storage.uploadKeys[0], existing.Slug, "png",
		"the fetched PNG must be stored under the article slug")
	assert.Equal(t, storage.uploadURL, updated.CoverURL,
		"the new external URL must be replaced by the stored object URL")
	assert.Equal(t, storage.uploadURL, repo.Items[updated.ID].CoverURL,
		"the stored cover URL must be persisted on the article")
}

// Without cover storage a valid upload has nowhere to go: Create must fail
// with ErrServiceUnavailable before any row is written.
func TestService_Create_NilStorageWithCoverFailsUnavailable(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        bytes.NewReader(fetchTestJPEG),
		Filename:    "x.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a cover with nil storage must surface ErrServiceUnavailable, got %v", err)
	assert.Zero(t, repo.CreateCalls, "no row may be written when cover storage is not configured")
	assert.Empty(t, repo.Items)
}

// Without cover storage a rotation has nowhere to go: Update must fail with
// ErrServiceUnavailable before the repository is written.
func TestService_Update_NilStorageWithCoverFailsUnavailable(t *testing.T) {
	repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
	plain := NewNewsService(repo.StubRepo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)

	seed, err := plain.Create(context.Background(), validInput())
	require.NoError(t, err)
	require.Zero(t, repo.updateCalls)

	svc := NewNewsService(repo.StubRepo, slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        bytes.NewReader(fetchTestJPEG),
		Filename:    "x.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	updated, err := svc.Update(context.Background(), seed.Slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a cover with nil storage must surface ErrServiceUnavailable, got %v", err)
	assert.Zero(t, repo.updateCalls, "no row may be updated when cover storage is not configured")
}

// --- Video: presign, pending uploads, embed links, update/delete cleanup ---
// Video presigns, pending keys, embeds and cleanup on update and delete.

func TestVideo_Constants(t *testing.T) {
	assert.Equal(t, 500<<20, MaxVideoBytes, "MaxVideoBytes must cap one video at 500 MB")
	assert.Equal(t, 15*time.Minute, VideoUploadTTL, "VideoUploadTTL must keep presigned PUTs alive for 15 minutes")
}

func TestVideo_Presign_AcceptsMP4AndWebM(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		ext         string
	}{
		{"mp4", "video/mp4", "mp4"},
		{"webm", "video/webm", "webm"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{presignURL: "https://r2.example/upload?sig=1"}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)

			before := time.Now()
			upload, err := svc.PresignVideoUpload(context.Background(), UploadRequest{
				ContentType: tt.contentType,
				Size:        1024,
			})

			require.NoError(t, err)
			require.NotNil(t, upload)
			assert.Equal(t, "https://r2.example/upload?sig=1", upload.UploadURL,
				"the upload URL must be what storage returned")
			assert.Regexp(t, regexp.MustCompile(`^pending/videos/[0-9a-f]{32}\.`+tt.ext+`$`), upload.Key,
				"the key must be pending/videos/<32 hex>.<ext from type>")
			require.Len(t, storage.presignKeys, 1)
			assert.Equal(t, upload.Key, storage.presignKeys[0])
			assert.Equal(t, []string{tt.contentType}, storage.presignType)
			assert.Equal(t, []int64{1024}, storage.presignSize)
			require.Len(t, storage.presignTTL, 1)
			assert.Equal(t, VideoUploadTTL, storage.presignTTL[0],
				"storage must receive the 15 minute TTL")
			assert.WithinDuration(t, before.Add(VideoUploadTTL), upload.ExpiresAt, 2*time.Minute,
				"ExpiresAt must be now plus 15 minutes")
			assert.Empty(t, repo.Items)
		})
	}
}

func TestVideo_Presign_RejectsTypeAndSize(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		size        int64
	}{
		{"quicktime", "video/quicktime", 1024},
		{"png image", "image/png", 1024},
		{"empty type", "", 1024},
		{"json", "application/json", 1024},
		{"zero size", "video/mp4", 0},
		{"negative size", "video/webm", -1},
		{"over limit", "video/mp4", int64(MaxVideoBytes) + 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{presignURL: "https://r2.example/upload"}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)

			upload, err := svc.PresignVideoUpload(context.Background(), UploadRequest{
				ContentType: tt.contentType,
				Size:        tt.size,
			})

			require.Error(t, err)
			assert.Nil(t, upload)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, storage.presignKeys, "invalid input must not reach storage")
			assert.Empty(t, repo.Items)
		})
	}
}

func TestVideo_Presign_AtMaxSizeOk(t *testing.T) {
	storage := &fakeMediaStorage{presignURL: "https://r2.example/upload"}
	svc := newVideoTestService(testsupport.NewStubRepo(), storage)

	upload, err := svc.PresignVideoUpload(context.Background(), UploadRequest{
		ContentType: "video/mp4",
		Size:        int64(MaxVideoBytes),
	})

	require.NoError(t, err)
	require.NotNil(t, upload)
	assert.Regexp(t, regexp.MustCompile(`^pending/videos/[0-9a-f]{32}\.mp4$`), upload.Key)
}

func TestVideo_Presign_StorageErrorUnavailable(t *testing.T) {
	storage := &fakeMediaStorage{presignErr: errors.New("r2 is down")}
	svc := newVideoTestService(testsupport.NewStubRepo(), storage)

	upload, err := svc.PresignVideoUpload(context.Background(), UploadRequest{
		ContentType: "video/mp4",
		Size:        1024,
	})

	require.Error(t, err)
	assert.Nil(t, upload)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a storage outage must surface ErrServiceUnavailable, got %v", err)
}

func TestVideo_Presign_NoStorageUnavailable(t *testing.T) {
	svc := NewNewsService(testsupport.NewStubRepo(), slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)

	upload, err := svc.PresignVideoUpload(context.Background(), UploadRequest{
		ContentType: "video/mp4",
		Size:        1024,
	})

	require.Error(t, err)
	assert.Nil(t, upload)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a missing video storage must surface ErrServiceUnavailable, got %v", err)
}

func TestVideo_Embed_NormalizesYouTubeAndVimeo(t *testing.T) {
	const ytID = "dQw4w9WgXcQ"
	ytCanonical := "https://www.youtube-nocookie.com/embed/" + ytID
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"watch", "https://www.youtube.com/watch?v=" + ytID, ytCanonical},
		{"watch extra params", "https://www.youtube.com/watch?v=" + ytID + "&list=PL123&t=10s", ytCanonical},
		{"watch http www", "http://www.youtube.com/watch?v=" + ytID, ytCanonical},
		{"watch mobile host", "https://m.youtube.com/watch?v=" + ytID, ytCanonical},
		{"watch bare host", "https://youtube.com/watch?v=" + ytID, ytCanonical},
		{"short link", "https://youtu.be/" + ytID, ytCanonical},
		{"shorts", "https://www.youtube.com/shorts/" + ytID, ytCanonical},
		{"embed", "https://www.youtube.com/embed/" + ytID, ytCanonical},
		{"nocookie", "https://www.youtube-nocookie.com/embed/" + ytID, ytCanonical},
		{"vimeo", "https://vimeo.com/123456789", "https://player.vimeo.com/video/123456789"},
		{"vimeo player", "https://player.vimeo.com/video/123456", "https://player.vimeo.com/video/123456"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)

			input := validInput()
			input.VideoURL = tt.raw

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			require.NotNil(t, created)
			require.NotNil(t, created.Video, "an embed link must attach a video")
			assert.Equal(t, models.VideoKindEmbed, created.Video.Kind)
			assert.Equal(t, tt.want, created.Video.URL, "the embed URL must be canonical")
			assert.Equal(t, tt.want, repo.Items[created.ID].Video.URL,
				"the canonical embed URL must be persisted")
			assert.Empty(t, storage.inspectKeys, "an embed needs no video storage")
			assert.Empty(t, storage.copySrc)
			assert.Empty(t, storage.deleteKeys)
		})
	}
}

func TestVideo_Embed_RejectsInvalid(t *testing.T) {
	const ytID = "dQw4w9WgXcQ"
	tests := []struct {
		name string
		raw  string
	}{
		{"evil host", "https://evil.com/watch?v=" + ytID},
		{"lookalike host", "https://youtube.com.evil.com/watch?v=" + ytID},
		{"javascript", "javascript:alert(1)"},
		{"short id", "https://www.youtube.com/watch?v=short"},
		{"long id", "https://www.youtube.com/watch?v=toolongid123456789"},
		{"bad chars id", "https://www.youtube.com/watch?v=bad!!id!!!!!"},
		{"missing v param", "https://www.youtube.com/watch"},
		{"youtu short id", "https://youtu.be/short"},
		{"vimeo non-digit", "https://vimeo.com/abc123"},
		{"vimeo missing id", "https://vimeo.com/"},
		{"vimeo mixed id", "https://player.vimeo.com/video/12ab34"},
		{"non-url text", "just some text, not a url"},
		{"empty path youtube", "https://www.youtube.com/"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)

			input := validInput()
			input.VideoURL = tt.raw

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Zero(t, repo.CreateCalls, "an invalid embed must be rejected before any repository write")
			assert.Empty(t, repo.Items)
			assert.Empty(t, storage.inspectKeys)
		})
	}
}

func TestVideo_Embed_NeedsNoMediaStorage(t *testing.T) {
	svc := NewNewsService(testsupport.NewStubRepo(), slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)

	input := validInput()
	input.VideoURL = "https://youtu.be/dQw4w9WgXcQ"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.NotNil(t, created.Video)
	assert.Equal(t, models.VideoKindEmbed, created.Video.Kind)
	assert.Equal(t, "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ", created.Video.URL)
}

func TestVideo_Create_StorageURLWithoutCurrentInvalid(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{"other videos key", coverTestPublicBaseURL + "/videos/other-12345678.mp4"},
		{"covers key", coverTestPublicBaseURL + "/covers/x.jpg"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newVideoTestService(testsupport.NewStubRepo(), &fakeMediaStorage{})

			input := validInput()
			input.VideoURL = tt.raw

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
		})
	}
}

func TestVideo_Create_TextWithMarkerLinesSucceeds(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, &fakeMediaStorage{})

	input := validInput()
	input.Text = "a\n[video]\nb\n[video]\nc"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err, "the backend no longer interprets [video] lines in the text")
	require.NotNil(t, created)
	assert.Nil(t, created.Video)
	require.Contains(t, repo.Items, created.ID)
	assert.Equal(t, "<p>a<br>[video]<br>b<br>[video]<br>c</p>", repo.Items[created.ID].Text,
		"marker lines stay literal text")
}

func TestVideo_Create_VideoKeyInvalidFormat(t *testing.T) {
	hex32 := "0123456789abcdef0123456789abcdef"
	tests := []struct {
		name string
		key  string
	}{
		{"wrong prefix", "videos/other/" + hex32 + ".mp4"},
		{"final location", "videos/some-slug-abcdef12.mp4"},
		{"old pending prefix", "videos/pending/" + hex32 + ".mp4"},
		{"short hex", "pending/videos/abc123.mp4"},
		{"31 hex", "pending/videos/" + strings.Repeat("a", 31) + ".mp4"},
		{"33 hex", "pending/videos/" + strings.Repeat("a", 33) + ".mp4"},
		{"traversal", "pending/videos/../evil.mp4"},
		{"mov ext", "pending/videos/" + hex32 + ".mov"},
		{"no ext", "pending/videos/" + hex32},
		{"upper ext", "pending/videos/" + hex32 + ".MP4"},
		{"upper hex", "pending/videos/" + strings.ToUpper(hex32) + ".mp4"},
		{"covers key", "covers/slug-abcdef12.mp4"},
		{"bare name", "evil.mp4"},
		{"empty", ""},
	}

	// Empty means no video, not an error: drop it from the invalid table.
	valid := tests[:len(tests)-1]

	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{
				inspectSize: 8,
				inspectHead: videoTestMP4Head(),
				copyURL:     coverTestPublicBaseURL + "/videos/x-abcdef12.mp4",
			}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)

			input := validInput()
			if tt.key != "" {
				input.VideoKey = tt.key
			} else {
				input.VideoKey = " "
			}

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, storage.inspectKeys, "an invalid key format must not reach storage")
			assert.Empty(t, storage.deleteKeys, "an invalid key format must delete nothing")
			assert.Empty(t, storage.copySrc)
			assert.Zero(t, repo.CreateCalls)
			assert.Empty(t, repo.Items)
		})
	}
}

func TestVideo_Create_VideoKeyInspectNotFound(t *testing.T) {
	storage := &fakeMediaStorage{inspectErr: errs.ErrObjectNotFound}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)

	input := validInput()
	input.VideoKey = videoTestPendingKey("mp4")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "a missing pending object must be invalid, got %v", err)
	assert.Equal(t, []string{videoTestPendingKey("mp4")}, storage.inspectKeys)
	assert.Empty(t, storage.deleteKeys, "a missing object must not be deleted")
	assert.Empty(t, storage.copySrc, "a missing object must not be copied")
	assert.Empty(t, repo.Items, "no row may survive a missing pending object")
}

func TestVideo_Create_VideoKeyOversized(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	storage := &fakeMediaStorage{
		inspectSize: int64(MaxVideoBytes) + 1,
		inspectHead: videoTestMP4Head(),
	}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)

	input := validInput()
	input.VideoKey = pending

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Equal(t, []string{pending}, storage.deleteKeys,
		"an oversized pending object must be deleted right away")
	assert.Empty(t, storage.copySrc)
	assert.Empty(t, repo.Items)
}

func TestVideo_Create_VideoKeyBadSignature(t *testing.T) {
	tests := []struct {
		name string
		key  string
		head []byte
	}{
		{"plain text as mp4", videoTestPendingKey("mp4"), []byte("hello world, not a video")},
		{"png as mp4", videoTestPendingKey("mp4"), []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}},
		{"webm bytes under mp4", videoTestPendingKey("mp4"), videoTestWebMHead()},
		{"mp4 bytes under webm", videoTestPendingKey("webm"), videoTestMP4Head()},
		{"short input", videoTestPendingKey("mp4"), []byte{0x00, 0x01}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{inspectSize: int64(len(tt.head)), inspectHead: tt.head}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)

			input := validInput()
			input.VideoKey = tt.key

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Equal(t, []string{tt.key}, storage.deleteKeys,
				"an invalid pending object must be deleted right away")
			assert.Empty(t, storage.copySrc, "bad content must not be copied")
			assert.Empty(t, repo.Items)
		})
	}
}

func TestVideo_Create_VideoKeyInspectErrorUnavailable(t *testing.T) {
	storage := &fakeMediaStorage{inspectErr: errors.New("r2 is down")}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)

	input := validInput()
	input.VideoKey = videoTestPendingKey("mp4")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a storage outage must surface ErrServiceUnavailable, got %v", err)
	assert.Empty(t, storage.deleteKeys, "a storage outage must delete nothing")
	assert.Empty(t, repo.Items)
}

func TestVideo_Create_VideoKeySuccess(t *testing.T) {
	tests := []struct {
		name string
		ext  string
		head func() []byte
	}{
		{"mp4", "mp4", videoTestMP4Head},
		{"webm", "webm", videoTestWebMHead},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pending := videoTestPendingKey(tt.ext)
			storage := &fakeMediaStorage{
				inspectSize: 12345,
				inspectHead: tt.head(),
			}
			storage.copyURL = coverTestPublicBaseURL + "/videos/final-abcdef12." + tt.ext
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)
			ctx := context.Background()

			input := validInput()
			input.VideoKey = pending

			created, err := svc.Create(ctx, input)

			require.NoError(t, err)
			require.NotNil(t, created)
			require.NotNil(t, created.Video, "a valid pending object must attach a file video")
			assert.Equal(t, models.VideoKindFile, created.Video.Kind)
			assert.Equal(t, storage.copyURL, created.Video.URL)
			assert.Equal(t, storage.copyURL, repo.Items[created.ID].Video.URL,
				"the copied video URL must be persisted")
			require.Len(t, storage.inspectKeys, 1)
			assert.Equal(t, pending, storage.inspectKeys[0])
			require.Len(t, storage.inspectN, 1)
			assert.Equal(t, 512, storage.inspectN[0], "Inspect must read the first 512 bytes")
			require.Len(t, storage.copySrc, 1)
			assert.Equal(t, pending, storage.copySrc[0])
			require.Len(t, storage.copyDst, 1)
			assertVideoDstKey(t, storage.copyDst[0], created.Slug, tt.ext,
				"the copy destination must be videos/<slug>-<8 hex>.<ext>")
			assert.Contains(t, storage.deleteKeys, pending,
				"the pending object must be deleted afterwards")
		})
	}
}

func TestVideo_Create_VideoKeyCopyErrorRemovesRow(t *testing.T) {
	storage := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: videoTestMP4Head(),
		copyErr:     errors.New("copy failed"),
	}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newVideoTestService(repo, storage)

	input := validInput()
	input.VideoKey = videoTestPendingKey("mp4")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a copy failure must surface ErrServiceUnavailable, got %v", err)
	require.Len(t, repo.createIDs, 1, "the row must have been inserted before the copy")
	assert.Equal(t, 1, repo.deleteCalls, "the half-created row must be removed")
	assert.Empty(t, repo.Items)
}

func TestVideo_Create_VideoKeySaveFailureCleansCopy(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	storage := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: videoTestMP4Head(),
	}
	storage.echoBase = coverTestPublicBaseURL
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	repo.UpdateErr = errors.New("database is down")
	svc := newVideoTestService(repo, storage)

	input := validInput()
	input.VideoKey = pending

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err, "a failed video URL save must fail the create")
	assert.Nil(t, created)
	require.Len(t, storage.copyDst, 1, "the pending object must have been copied before the save")
	assert.Contains(t, storage.deleteKeys, storage.copyDst[0],
		"the new copy must be deleted when saving its URL fails")
	assert.NotContains(t, storage.deleteKeys, pending,
		"the pending object must stay so the editor can retry")
	assert.Equal(t, 1, repo.deleteCalls, "the inserted row must be removed")
	assert.Empty(t, repo.Items)
}

func TestVideo_Create_VideoKeyWinsOverURL(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	storage := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: videoTestMP4Head(),
		copyURL:     coverTestPublicBaseURL + "/videos/winner-abcdef12.mp4",
	}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)

	input := validInput()
	input.VideoKey = pending
	input.VideoURL = "https://youtu.be/dQw4w9WgXcQ"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.NotNil(t, created.Video)
	assert.Equal(t, models.VideoKindFile, created.Video.Kind, "VideoKey must win over VideoURL")
	assert.Equal(t, storage.copyURL, created.Video.URL)
}

func TestVideo_Create_VideoKeyNoStorageUnavailable(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)

	input := validInput()
	input.VideoKey = videoTestPendingKey("mp4")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a video key with no video storage must surface ErrServiceUnavailable, got %v", err)
	assert.Zero(t, repo.CreateCalls, "no row may be written without video storage")
	assert.Empty(t, repo.Items)
}

func TestVideo_Update_KeepCurrentFileURL(t *testing.T) {
	storage := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	currentURL := coverTestPublicBaseURL + "/videos/" + slug + "-abcdef12.mp4"
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: currentURL})

	input := validInput()
	input.VideoURL = currentURL

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.NotNil(t, updated.Video)
	assert.Equal(t, models.VideoKindFile, updated.Video.Kind)
	assert.Equal(t, currentURL, updated.Video.URL, "the current file video must be kept")
	assert.Empty(t, storage.inspectKeys, "keeping the video must not touch storage")
	assert.Empty(t, storage.copySrc)
	assert.Empty(t, storage.deleteKeys, "keeping the video must delete nothing")
}

func TestVideo_Update_ReplaceWithVideoKey(t *testing.T) {
	storage := &fakeMediaStorage{
		inspectSize: 200,
		inspectHead: videoTestMP4Head(),
		echoBase:    coverTestPublicBaseURL,
	}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})
	pending := videoTestPendingKey("mp4")

	input := validInput()
	input.VideoKey = pending

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.NotNil(t, updated.Video)
	assert.Equal(t, models.VideoKindFile, updated.Video.Kind)
	require.Len(t, storage.copySrc, 1)
	assert.Equal(t, coverTestPublicBaseURL+"/"+storage.copyDst[0], updated.Video.URL)
	assert.Equal(t, pending, storage.copySrc[0])
	assertVideoDstKey(t, storage.copyDst[0], slug, "mp4")
	assert.Contains(t, storage.deleteKeys, pending, "the pending object must be deleted")
	assert.Contains(t, storage.deleteKeys, oldKey, "the old file must be deleted after the save")
}

func TestVideo_Update_ReplaceWithEmbed(t *testing.T) {
	storage := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})

	input := validInput()
	input.VideoURL = "https://youtu.be/dQw4w9WgXcQ"

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.NotNil(t, updated.Video)
	assert.Equal(t, models.VideoKindEmbed, updated.Video.Kind)
	assert.Equal(t, "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ", updated.Video.URL)
	assert.Equal(t, []string{oldKey}, storage.deleteKeys,
		"the previous owned file must be deleted after the save")
}

func TestVideo_Update_ClearWithEmpty(t *testing.T) {
	storage := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})

	input := validInput()

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Nil(t, updated.Video, "empty video fields must clear the video")
	assert.Equal(t, []string{oldKey}, storage.deleteKeys)
}

func TestVideo_Update_RejectsForeignStorageURL(t *testing.T) {
	slug := "video-article"
	currentURL := coverTestPublicBaseURL + "/videos/" + slug + "-abcdef12.mp4"
	tests := []struct {
		name string
		raw  string
	}{
		{"other videos key", coverTestPublicBaseURL + "/videos/other-12345678.mp4"},
		{"same prefix different suffix", coverTestPublicBaseURL + "/videos/" + slug + "-00000000.mp4"},
		{"covers key", coverTestPublicBaseURL + "/covers/x.jpg"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)
			ctx := context.Background()

			seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: currentURL})

			input := validInput()
			input.VideoURL = tt.raw

			updated, err := svc.Update(ctx, slug, input)

			require.Error(t, err)
			assert.Nil(t, updated)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, storage.deleteKeys, "a rejected URL must delete nothing")
			stored := repo.Items[seededID(repo, slug)]
			require.NotNil(t, stored.Video)
			assert.Equal(t, currentURL, stored.Video.URL, "the stored video must stay untouched")
		})
	}
}

func TestVideo_Update_SaveFailureKeepsOld(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	storage := &fakeMediaStorage{
		inspectSize: 200,
		inspectHead: videoTestMP4Head(),
		echoBase:    coverTestPublicBaseURL,
	}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})
	repo.UpdateErr = errors.New("database is down")

	input := validInput()
	input.VideoKey = pending

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	require.Len(t, storage.copyDst, 1, "the new copy must have been written before the save")
	assert.Contains(t, storage.deleteKeys, storage.copyDst[0], "the new copy must be deleted")
	assert.NotContains(t, storage.deleteKeys, oldKey, "the old file must survive a failed update")
	id := seededID(repo, slug)
	assert.Equal(t, oldURL, repo.Items[id].Video.URL)
}

func TestVideo_Update_ClearEmbedNoStorageCall(t *testing.T) {
	storage := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "embed-article"
	seedVideoArticle(repo, slug, &models.Video{
		Kind: models.VideoKindEmbed,
		URL:  "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ",
	})

	input := validInput()

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Nil(t, updated.Video, "empty fields must clear an embed video")
	assert.Empty(t, storage.deleteKeys, "clearing an embed must not touch storage")
}

func TestVideo_Delete_RemovesOwnedFile(t *testing.T) {
	storage := &fakeMediaStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	key := "videos/" + slug + "-abcdef12.mp4"
	seeded := seedVideoArticle(repo.StubRepo, slug, &models.Video{
		Kind: models.VideoKindFile,
		URL:  coverTestPublicBaseURL + "/" + key,
	})

	err := svc.Delete(ctx, seeded.Slug)

	require.NoError(t, err)
	assert.Equal(t, []string{key}, storage.deleteKeys)
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestVideo_Delete_StorageErrorStillSucceeds(t *testing.T) {
	storage := &fakeMediaStorage{deleteErr: errors.New("r2 is down")}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	key := "videos/" + slug + "-abcdef12.mp4"
	seeded := seedVideoArticle(repo.StubRepo, slug, &models.Video{
		Kind: models.VideoKindFile,
		URL:  coverTestPublicBaseURL + "/" + key,
	})

	err := svc.Delete(ctx, seeded.Slug)

	require.NoError(t, err, "a video cleanup failure must not fail the article deletion")
	assert.Equal(t, []string{key}, storage.deleteKeys)
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestVideo_Delete_EmbedNoStorageCall(t *testing.T) {
	storage := &fakeMediaStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	seeded := seedVideoArticle(repo.StubRepo, "embed-article", &models.Video{
		Kind: models.VideoKindEmbed,
		URL:  "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ",
	})

	err := svc.Delete(ctx, seeded.Slug)

	require.NoError(t, err)
	assert.Empty(t, storage.deleteKeys, "deleting an embed video must not touch storage")
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestVideo_Update_VideoKeyCopyErrorKeepsOld(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	storage := &fakeMediaStorage{
		inspectSize: 200,
		inspectHead: videoTestMP4Head(),
		copyErr:     errors.New("copy failed"),
	}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})

	input := validInput()
	input.VideoKey = pending

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a copy failure must surface ErrServiceUnavailable, got %v", err)
	require.Len(t, storage.copySrc, 1, "the pending object must have been copied before the failure")
	assert.Equal(t, pending, storage.copySrc[0])
	assert.NotContains(t, storage.deleteKeys, oldKey, "the old file must survive a failed copy")
	assert.NotContains(t, storage.deleteKeys, pending, "a failed copy must delete nothing")
	id := seededID(repo, slug)
	require.NotNil(t, repo.Items[id])
	require.NotNil(t, repo.Items[id].Video)
	assert.Equal(t, oldURL, repo.Items[id].Video.URL, "the stored video must stay untouched")
}

func TestVideo_Delete_NoStorageWithFileVideoSucceeds(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)
	ctx := context.Background()

	slug := "video-article"
	key := "videos/" + slug + "-abcdef12.mp4"
	seeded := seedVideoArticle(repo, slug, &models.Video{
		Kind: models.VideoKindFile,
		URL:  coverTestPublicBaseURL + "/" + key,
	})

	var err error

	require.NotPanics(t, func() {
		err = svc.Delete(ctx, seeded.Slug)
	}, "deleting a file video without video storage must not panic")
	require.NoError(t, err)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestVideo_Update_VideoKeyInvalidFormatDeletesNothing(t *testing.T) {
	hex32 := "0123456789abcdef0123456789abcdef"
	tests := []struct {
		name string
		key  string
	}{
		{"wrong prefix", "videos/other/" + hex32 + ".mp4"},
		{"old pending prefix", "videos/pending/" + hex32 + ".mp4"},
		{"short hex", "pending/videos/abc123.mp4"},
		{"traversal", "pending/videos/../evil.mp4"},
		{"mov ext", "pending/videos/" + hex32 + ".mov"},
		{"upper ext", "pending/videos/" + hex32 + ".MP4"},
		{"bare name", "evil.mp4"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{
				inspectSize: 8,
				inspectHead: videoTestMP4Head(),
			}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)
			ctx := context.Background()

			slug := "video-article"
			oldKey := "videos/" + slug + "-abcdef12.mp4"
			oldURL := coverTestPublicBaseURL + "/" + oldKey
			seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})

			input := validInput()
			input.VideoKey = tt.key

			updated, err := svc.Update(ctx, slug, input)

			require.Error(t, err)
			assert.Nil(t, updated)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, storage.inspectKeys, "an invalid key format must not reach storage")
			assert.Empty(t, storage.deleteKeys, "an invalid key format must delete nothing")
			assert.Empty(t, storage.copySrc)
			stored := repo.Items[seededID(repo, slug)]
			require.NotNil(t, stored.Video)
			assert.Equal(t, oldURL, stored.Video.URL, "the stored video must stay untouched")
		})
	}
}

func TestVideo_Update_VideoKeyInspectNotFoundDeletesNothing(t *testing.T) {
	storage := &fakeMediaStorage{inspectErr: errs.ErrObjectNotFound}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})
	pending := videoTestPendingKey("mp4")

	input := validInput()
	input.VideoKey = pending

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "a missing pending object must be invalid, got %v", err)
	assert.Equal(t, []string{pending}, storage.inspectKeys)
	assert.Empty(t, storage.deleteKeys, "a missing object must not be deleted")
	assert.Empty(t, storage.copySrc, "a missing object must not be copied")
	stored := repo.Items[seededID(repo, slug)]
	require.NotNil(t, stored.Video)
	assert.Equal(t, oldURL, stored.Video.URL, "the stored video must stay untouched")
}

func TestVideo_Update_VideoKeyOversizedDeletesPending(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	storage := &fakeMediaStorage{
		inspectSize: int64(MaxVideoBytes) + 1,
		inspectHead: videoTestMP4Head(),
	}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})

	input := validInput()
	input.VideoKey = pending

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Equal(t, []string{pending}, storage.deleteKeys,
		"an oversized pending object must be deleted right away")
	assert.Empty(t, storage.copySrc)
	stored := repo.Items[seededID(repo, slug)]
	require.NotNil(t, stored.Video)
	assert.Equal(t, oldURL, stored.Video.URL, "the stored video must stay untouched")
}

func TestVideo_Update_VideoKeyBadSignatureDeletesPending(t *testing.T) {
	tests := []struct {
		name string
		key  string
		head []byte
	}{
		{"plain text as mp4", videoTestPendingKey("mp4"), []byte("hello world, not a video")},
		{"png as mp4", videoTestPendingKey("mp4"), []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}},
		{"webm bytes under mp4", videoTestPendingKey("mp4"), videoTestWebMHead()},
		{"mp4 bytes under webm", videoTestPendingKey("webm"), videoTestMP4Head()},
		{"short input", videoTestPendingKey("mp4"), []byte{0x00, 0x01}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{inspectSize: int64(len(tt.head)), inspectHead: tt.head}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)
			ctx := context.Background()

			slug := "video-article"
			oldKey := "videos/" + slug + "-abcdef12.mp4"
			oldURL := coverTestPublicBaseURL + "/" + oldKey
			seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})

			input := validInput()
			input.VideoKey = tt.key

			updated, err := svc.Update(ctx, slug, input)

			require.Error(t, err)
			assert.Nil(t, updated)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Equal(t, []string{tt.key}, storage.deleteKeys,
				"an invalid pending object must be deleted right away")
			assert.Empty(t, storage.copySrc, "bad content must not be copied")
			stored := repo.Items[seededID(repo, slug)]
			require.NotNil(t, stored.Video)
			assert.Equal(t, oldURL, stored.Video.URL, "the stored video must stay untouched")
		})
	}
}

func TestVideo_Update_VideoKeyInspectErrorDeletesNothing(t *testing.T) {
	storage := &fakeMediaStorage{inspectErr: errors.New("r2 is down")}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})
	pending := videoTestPendingKey("mp4")

	input := validInput()
	input.VideoKey = pending

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a storage outage must surface ErrServiceUnavailable, got %v", err)
	assert.Empty(t, storage.deleteKeys, "a storage outage must delete nothing")
	stored := repo.Items[seededID(repo, slug)]
	require.NotNil(t, stored.Video)
	assert.Equal(t, oldURL, stored.Video.URL, "the stored video must stay untouched")
}

func TestVideo_Create_VideoKeyValidationDeleteErrorStillInvalid(t *testing.T) {
	tests := []struct {
		name string
		key  string
		head []byte
		size int64
	}{
		{"oversized", videoTestPendingKey("mp4"), videoTestMP4Head(), int64(MaxVideoBytes) + 1},
		{"bad signature", videoTestPendingKey("mp4"), []byte("hello world, not a video"), int64(len("hello world, not a video"))},
		{"ext mismatch", videoTestPendingKey("webm"), videoTestMP4Head(), int64(32)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{
				inspectSize: tt.size,
				inspectHead: tt.head,
				deleteErr:   errors.New("delete failed"),
			}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)

			input := validInput()
			input.VideoKey = tt.key

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput),
				"a failed cleanup must keep the validation error, got %v", err)
			assert.Equal(t, []string{tt.key}, storage.deleteKeys,
				"the invalid pending object must still be offered for deletion")
			assert.Empty(t, storage.copySrc)
			assert.Empty(t, repo.Items)
		})
	}
}

func TestVideo_Update_VideoKeyValidationDeleteErrorStillInvalid(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	storage := &fakeMediaStorage{
		inspectSize: int64(MaxVideoBytes) + 1,
		inspectHead: videoTestMP4Head(),
		deleteErr:   errors.New("delete failed"),
	}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})

	input := validInput()
	input.VideoKey = pending

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput),
		"a failed cleanup must keep the validation error, got %v", err)
	assert.Equal(t, []string{pending}, storage.deleteKeys,
		"the invalid pending object must still be offered for deletion")
	assert.Empty(t, storage.copySrc)
	stored := repo.Items[seededID(repo, slug)]
	require.NotNil(t, stored.Video)
	assert.Equal(t, oldURL, stored.Video.URL, "the stored video must stay untouched")
}

// --- Images: presign, pending uploads, links, order, limits, cleanup ---
// Image presigns, pending keys and links, order and limits, update and delete cleanup.

func TestImages_MaxImagesIsTen(t *testing.T) {
	assert.Equal(t, 10, MaxImages, "at most 10 extra images per article")
}

func TestImage_Presign_AcceptsImages(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		ext         string
	}{
		{"jpeg", "image/jpeg", "jpg"},
		{"png", "image/png", "png"},
		{"webp", "image/webp", "webp"},
		{"gif", "image/gif", "gif"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{presignURL: "https://r2.example/upload?sig=1"}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, storage, &fakeImageStorage{}, nil)

			before := time.Now()
			upload, err := svc.PresignImageUpload(context.Background(), UploadRequest{
				ContentType: tt.contentType,
				Size:        1024,
			})

			require.NoError(t, err)
			require.NotNil(t, upload)
			assert.Equal(t, "https://r2.example/upload?sig=1", upload.UploadURL,
				"the upload URL must be what storage returned")
			assert.Regexp(t, regexp.MustCompile(`^pending/images/[0-9a-f]{32}\.`+tt.ext+`$`), upload.Key,
				"the key must be pending/images/<32 hex>.<ext from type>")
			require.Len(t, storage.presignKeys, 1)
			assert.Equal(t, upload.Key, storage.presignKeys[0])
			assert.Equal(t, []string{tt.contentType}, storage.presignType)
			assert.Equal(t, []int64{1024}, storage.presignSize)
			require.Len(t, storage.presignTTL, 1)
			assert.Equal(t, VideoUploadTTL, storage.presignTTL[0],
				"storage must receive the 15 minute TTL")
			assert.WithinDuration(t, before.Add(VideoUploadTTL), upload.ExpiresAt, 2*time.Minute,
				"ExpiresAt must be now plus 15 minutes")
			assert.Empty(t, repo.Items)
		})
	}
}

func TestImage_Presign_RejectsTypeAndSize(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		size        int64
	}{
		{"mp4 video", "video/mp4", 1024},
		{"webm video", "video/webm", 1024},
		{"tiff image", "image/tiff", 1024},
		{"bmp image", "image/bmp", 1024},
		{"jpg mime alias", "image/jpg", 1024},
		{"empty type", "", 1024},
		{"upper MIME", "IMAGE/JPEG", 1024},
		{"json", "application/json", 1024},
		{"zero size", "image/jpeg", 0},
		{"negative size", "image/png", -1},
		{"over limit", "image/jpeg", int64(MaxCoverBytes) + 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{presignURL: "https://r2.example/upload"}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, storage, &fakeImageStorage{}, nil)

			upload, err := svc.PresignImageUpload(context.Background(), UploadRequest{
				ContentType: tt.contentType,
				Size:        tt.size,
			})

			require.Error(t, err)
			assert.Nil(t, upload)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, storage.presignKeys, "invalid input must not reach storage")
			assert.Empty(t, repo.Items)
		})
	}
}

func TestImage_Presign_AtMaxSizeOk(t *testing.T) {
	storage := &fakeMediaStorage{presignURL: "https://r2.example/upload"}
	svc := newImageTestService(testsupport.NewStubRepo(), storage, &fakeImageStorage{}, nil)

	upload, err := svc.PresignImageUpload(context.Background(), UploadRequest{
		ContentType: "image/jpeg",
		Size:        int64(MaxCoverBytes),
	})

	require.NoError(t, err)
	require.NotNil(t, upload)
	assert.Regexp(t, regexp.MustCompile(`^pending/images/[0-9a-f]{32}\.jpg$`), upload.Key)
}

func TestImage_Presign_StorageErrorUnavailable(t *testing.T) {
	storage := &fakeMediaStorage{presignErr: errors.New("r2 is down")}
	svc := newImageTestService(testsupport.NewStubRepo(), storage, &fakeImageStorage{}, nil)

	upload, err := svc.PresignImageUpload(context.Background(), UploadRequest{
		ContentType: "image/jpeg",
		Size:        1024,
	})

	require.Error(t, err)
	assert.Nil(t, upload)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a storage outage must surface ErrServiceUnavailable, got %v", err)
}

func TestImage_Presign_NoStorageUnavailable(t *testing.T) {
	svc := NewNewsService(testsupport.NewStubRepo(), slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)

	upload, err := svc.PresignImageUpload(context.Background(), UploadRequest{
		ContentType: "image/jpeg",
		Size:        1024,
	})

	require.Error(t, err)
	assert.Nil(t, upload)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a missing media storage must surface ErrServiceUnavailable, got %v", err)
}

func TestImage_Create_PendingSuccess(t *testing.T) {
	tests := []struct {
		name string
		ext  string
		head []byte
		size int64
	}{
		{"jpg", "jpg", fetchTestJPEG, 12345},
		{"png at max size", "png", fetchTestPNG, int64(MaxCoverBytes)},
		{"webp", "webp", coverTestWEBP, 100},
		{"gif", "gif", imageTestGIF, 100},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pending := imageTestPendingKey(tt.ext)
			storage := &fakeMediaStorage{
				inspectSize: tt.size,
				inspectHead: tt.head,
				copyURL:     coverTestPublicBaseURL + "/images/final-abcdef12." + tt.ext,
			}
			repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
			svc := newImageTestService(repo, storage, &fakeImageStorage{}, nil)

			input := validInput()
			input.Images = imageInputs(pending)

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			require.NotNil(t, created)
			require.Len(t, created.ImageURLs, 1, "a valid pending object must attach one image")
			assert.Equal(t, storage.copyURL, created.ImageURLs[0])
			assert.Equal(t, storage.copyURL, repo.Items[created.ID].ImageURLs[0],
				"the copied image URL must be persisted")
			require.Len(t, storage.inspectKeys, 1)
			assert.Equal(t, pending, storage.inspectKeys[0])
			require.Len(t, storage.inspectN, 1)
			assert.Equal(t, 512, storage.inspectN[0], "Inspect must read the first 512 bytes")
			require.Len(t, storage.copySrc, 1)
			assert.Equal(t, pending, storage.copySrc[0])
			require.Len(t, storage.copyDst, 1)
			assertImageDstKey(t, storage.copyDst[0], created.Slug, tt.ext,
				"the copy destination must be images/<slug>-<8 hex>.<ext>")
			assert.Contains(t, storage.deleteKeys, pending,
				"the pending object must be deleted afterwards")
			assert.Equal(t, 1, repo.updateCalls, "images are stored after the row INSERT, then one Update")
		})
	}
}

func TestImage_Create_MixedOrderPreserved(t *testing.T) {
	pending := imageTestPendingKey("png")
	media := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: fetchTestPNG,
		copyURL:     coverTestPublicBaseURL + "/images/mixed-aaaaaaaa.png",
		uploadURL:   coverTestPublicBaseURL + "/images/mixed-bbbbbbbb.jpg",
	}
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)

	link := "https://pics.example/shot"
	input := validInput()
	input.Images = imageInputs(pending, link)

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Equal(t, []string{media.copyURL, media.uploadURL}, created.ImageURLs,
		"the saved ImageURLs must follow the request order exactly")
	assert.Equal(t, created.ImageURLs, repo.Items[created.ID].ImageURLs,
		"the ordered ImageURLs must be persisted")
	require.Len(t, fetcher.calls, 1, "the external link must be fetched exactly once")
	assert.Equal(t, link, fetcher.calls[0])
	require.Len(t, media.uploadKeys, 1)
	assertImageDstKey(t, media.uploadKeys[0], created.Slug, "jpg",
		"the fetched JPEG must be stored under the slug key with the MIME ext")
	assert.Equal(t, []string{"image/jpeg"}, media.uploadTypes)
	assert.Equal(t, fetchTestJPEG, media.uploadBody, "the fetched bytes must be uploaded")
	require.Len(t, media.copyDst, 1)
	assertImageDstKey(t, media.copyDst[0], created.Slug, "png")
	assert.Contains(t, media.deleteKeys, pending)
}

func TestImage_Create_ExternalSuccessExtFromMIME(t *testing.T) {
	media := &fakeMediaStorage{uploadURL: coverTestPublicBaseURL + "/images/ext-cccccccc.webp"}
	fetcher := &fakeFetcher{data: coverTestWEBP, mime: "image/webp"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)

	input := validInput()
	input.Images = imageInputs("https://pics.example/image.png")

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, created.ImageURLs, 1)
	assert.Equal(t, media.uploadURL, created.ImageURLs[0],
		"the external URL must be replaced by the stored object URL")
	require.Len(t, media.uploadKeys, 1)
	assertImageDstKey(t, media.uploadKeys[0], created.Slug, "webp",
		"the key ext must come from the fetched MIME, not the link suffix")
	assert.Equal(t, []string{"image/webp"}, media.uploadTypes)
}

func TestImage_Create_RejectedBeforeStorage(t *testing.T) {
	hex32 := "0123456789abcdef0123456789abcdef"
	link := "https://pics.example/a"
	otherLink := "https://pics.example/b"
	tests := []struct {
		name   string
		images []string
	}{
		{"eleven items", imageTestElevenKeys()},
		{"duplicate pending", []string{imageTestPendingKey("jpg"), imageTestPendingKey("jpg")}},
		{"duplicate links", []string{link, link}},
		{"duplicate foreign is still duplicate", []string{link, otherLink, link}},
		{"videos key", []string{coverTestPublicBaseURL + "/videos/x-12345678.mp4"}},
		{"ad format key", []string{coverTestPublicBaseURL + "/ad-formats/x-12345678.png"}},
		{"traversal in storage url", []string{coverTestPublicBaseURL + "/images/../videos/x.mp4"}},
		{"empty string", []string{""}},
		{"blank string", []string{"   "}},
		{"non-url text", []string{"just some text, not a url"}},
		{"ftp scheme", []string{"ftp://example.com/x.jpg"}},
		{"videos prefix", []string{"pending/videos/" + hex32 + ".mp4"}},
		{"images prefix with mp4", []string{"pending/images/" + hex32 + ".mp4"}},
		{"short hex", []string{"pending/images/abc123.jpg"}},
		{"31 hex", []string{"pending/images/" + hex32[:31] + ".jpg"}},
		{"33 hex", []string{"pending/images/" + hex32 + "a.jpg"}},
		{"traversal", []string{"pending/images/../evil.jpg"}},
		{"unknown ext", []string{"pending/images/" + hex32 + ".bmp"}},
		{"jpeg ext is not canonical", []string{"pending/images/" + hex32 + ".jpeg"}},
		{"upper ext", []string{"pending/images/" + hex32 + ".JPG"}},
		{"upper hex", []string{"pending/images/" + "0123456789ABCDEF0123456789ABCDEF" + ".jpg"}},
		{"bare name", []string{"evil.jpg"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{
				inspectSize: 8,
				inspectHead: fetchTestJPEG,
				copyURL:     coverTestPublicBaseURL + "/images/x-abcdef12.jpg",
				uploadURL:   coverTestPublicBaseURL + "/images/x-abcdef12.jpg",
			}
			fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, media, nil, fetcher)

			input := validInput()
			input.Images = imageInputs(tt.images...)

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Zero(t, repo.CreateCalls, "a rejected image list must be refused before any repository write")
			assert.Empty(t, repo.Items)
			assert.Empty(t, media.inspectKeys, "a rejected image list must not reach storage")
			assert.Empty(t, media.copySrc)
			assert.Empty(t, media.deleteKeys, "a rejected image list must delete nothing")
			assert.Empty(t, media.uploadKeys, "a rejected image list must not upload")
			assert.Empty(t, fetcher.calls, "a rejected image list must not fetch")
		})
	}
}

func TestImage_Create_PendingNotFound(t *testing.T) {
	media := &fakeMediaStorage{inspectErr: errs.ErrObjectNotFound}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)

	input := validInput()
	input.Images = imageInputs(imageTestPendingKey("jpg"))

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "a missing pending object must be invalid, got %v", err)
	assert.Equal(t, []string{imageTestPendingKey("jpg")}, media.inspectKeys)
	assert.Empty(t, media.deleteKeys, "a missing object must not be deleted")
	assert.Empty(t, media.copySrc, "a missing object must not be copied")
	assert.Empty(t, repo.Items, "no row may survive a missing pending object")
}

func TestImage_Create_PendingOversized(t *testing.T) {
	pending := imageTestPendingKey("jpg")
	media := &fakeMediaStorage{
		inspectSize: int64(MaxCoverBytes) + 1,
		inspectHead: fetchTestJPEG,
	}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)

	input := validInput()
	input.Images = imageInputs(pending)

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Equal(t, []string{pending}, media.deleteKeys,
		"an oversized pending object must be deleted right away")
	assert.Empty(t, media.copySrc)
	assert.Empty(t, repo.Items)
}

func TestImage_Create_PendingBadSignature(t *testing.T) {
	tests := []struct {
		name string
		key  string
		head []byte
	}{
		{"plain text as jpg", imageTestPendingKey("jpg"), []byte("hello world, not an image")},
		{"png as jpg", imageTestPendingKey("jpg"), fetchTestPNG},
		{"jpeg as png", imageTestPendingKey("png"), fetchTestJPEG},
		{"webp as gif", imageTestPendingKey("gif"), coverTestWEBP},
		{"gif as webp", imageTestPendingKey("webp"), imageTestGIF},
		{"short input", imageTestPendingKey("jpg"), []byte{0x00, 0x01}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{inspectSize: int64(len(tt.head)), inspectHead: tt.head}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)

			input := validInput()
			input.Images = imageInputs(tt.key)

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Equal(t, []string{tt.key}, media.deleteKeys,
				"an invalid pending object must be deleted right away")
			assert.Empty(t, media.copySrc, "bad content must not be copied")
			assert.Empty(t, repo.Items)
		})
	}
}

func TestImage_Create_PendingInspectErrorUnavailable(t *testing.T) {
	media := &fakeMediaStorage{inspectErr: errors.New("r2 is down")}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)

	input := validInput()
	input.Images = imageInputs(imageTestPendingKey("jpg"))

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a storage outage must surface ErrServiceUnavailable, got %v", err)
	assert.Empty(t, media.deleteKeys, "a storage outage must delete nothing")
	assert.Empty(t, repo.Items)
}

func TestImage_Create_PendingValidationDeleteErrorStillInvalid(t *testing.T) {
	tests := []struct {
		name string
		key  string
		head []byte
		size int64
	}{
		{"oversized", imageTestPendingKey("jpg"), fetchTestJPEG, int64(MaxCoverBytes) + 1},
		{"bad signature", imageTestPendingKey("png"), fetchTestJPEG, int64(len(fetchTestJPEG))},
		{"ext mismatch", imageTestPendingKey("gif"), coverTestWEBP, int64(len(coverTestWEBP))},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{
				inspectSize: tt.size,
				inspectHead: tt.head,
				deleteErr:   errors.New("delete failed"),
			}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)

			input := validInput()
			input.Images = imageInputs(tt.key)

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput),
				"a failed cleanup must keep the validation error, got %v", err)
			assert.Equal(t, []string{tt.key}, media.deleteKeys,
				"the invalid pending object must still be offered for deletion")
			assert.Empty(t, media.copySrc)
			assert.Empty(t, repo.Items)
		})
	}
}

func TestImage_Create_ExternalUnsupportedType(t *testing.T) {
	media := &fakeMediaStorage{}
	fetcher := &fakeFetcher{data: fetchTestTIFF, mime: "image/tiff"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)

	input := validInput()
	input.Images = imageInputs("https://pics.example/image")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Zero(t, repo.CreateCalls,
		"an unsupported fetched image type must be rejected before any repository write")
	assert.Empty(t, media.uploadKeys)
	assert.Empty(t, media.copySrc)
}

func TestImage_Create_ExternalTooLarge(t *testing.T) {
	oversized := make([]byte, MaxCoverBytes+1)
	copy(oversized, fetchTestJPEG)
	media := &fakeMediaStorage{}
	fetcher := &fakeFetcher{data: oversized, mime: "image/jpeg"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)

	input := validInput()
	input.Images = imageInputs("https://pics.example/huge")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrPayloadTooLarge), "expected ErrPayloadTooLarge, got %v", err)
	assert.Zero(t, repo.CreateCalls, "an oversized fetch must be rejected before any repository write")
	assert.Empty(t, media.uploadKeys, "an oversized fetch must not be uploaded")
}

func TestImage_Create_FetchErrors(t *testing.T) {
	invalidErr := errs.NewValidationError("images", "host is blocked")
	plainErr := errors.New("connection reset")
	tests := []struct {
		name     string
		fetchErr error
		check    func(t *testing.T, err error)
	}{
		{"validation stays invalid", invalidErr, func(t *testing.T, err error) {
			t.Helper()
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
		}},
		{"plain error as is", plainErr, func(t *testing.T, err error) {
			t.Helper()
			assert.True(t, errors.Is(err, plainErr), "a fetch error must be returned as-is, got %v", err)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{}
			fetcher := &fakeFetcher{err: tt.fetchErr}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, media, nil, fetcher)

			input := validInput()
			input.Images = imageInputs("https://pics.example/image")

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			tt.check(t, err)
			assert.Zero(t, repo.CreateCalls, "a failed fetch must abort before any repository write")
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, media.copySrc)
		})
	}
}

func TestImage_Create_NilMediaWithPendingUnavailable(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := NewNewsService(repo, slog.New(&captureHandler{}), &fakeImageStorage{}, nil, coverTestPublicBaseURL, nil, nil, nil, nil)

	input := validInput()
	input.Images = imageInputs(imageTestPendingKey("jpg"))

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a image pending key with no media storage must surface ErrServiceUnavailable, got %v", err)
	assert.Zero(t, repo.CreateCalls, "no row may be written without media storage")
	assert.Empty(t, repo.Items)
}

func TestImage_Create_NilMediaWithLinkUnavailable(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := NewNewsService(repo, slog.New(&captureHandler{}), &fakeImageStorage{}, nil, coverTestPublicBaseURL, &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}, nil, nil, nil)

	input := validInput()
	input.Images = imageInputs("https://pics.example/image")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a image link with no media storage must surface ErrServiceUnavailable, got %v", err)
	assert.Zero(t, repo.CreateCalls, "no row may be written without media storage")
}

func TestImage_Create_NilFetcherWithLinkUnavailable(t *testing.T) {
	media := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, nil)

	input := validInput()
	input.Images = imageInputs("https://pics.example/image")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a image link with no fetcher must surface ErrServiceUnavailable, got %v", err)
	assert.Zero(t, repo.CreateCalls, "no row may be written without a fetcher")
	assert.Empty(t, media.uploadKeys)
}

func TestImage_Create_NilImageStorageWithLinkSucceeds(t *testing.T) {
	media := &fakeMediaStorage{uploadURL: coverTestPublicBaseURL + "/images/link-abcdef12.jpg"}
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)

	input := validInput()
	input.Images = imageInputs("https://pics.example/image")

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err, "a link image needs media and fetcher but not image storage")
	require.NotNil(t, created)
	require.Len(t, created.ImageURLs, 1)
	assert.Equal(t, media.uploadURL, created.ImageURLs[0],
		"the external URL must be replaced by the stored object URL")
	require.Len(t, media.uploadKeys, 1)
	assertImageDstKey(t, media.uploadKeys[0], created.Slug, "jpg",
		"the fetched JPEG must be stored under images/<slug>-<8 hex>.<ext>")
	assert.Equal(t, []string{"image/jpeg"}, media.uploadTypes)
	assert.Equal(t, fetchTestJPEG, media.uploadBody, "the fetched bytes must be uploaded")
	assert.Equal(t, created.ImageURLs, repo.Items[created.ID].ImageURLs,
		"the stored image URL must be persisted")
}

func TestImage_Create_CopyErrorRemovesRow(t *testing.T) {
	media := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: fetchTestJPEG,
		copyErr:     errors.New("copy failed"),
	}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)

	input := validInput()
	input.Images = imageInputs(imageTestPendingKey("jpg"))

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a copy failure must surface ErrServiceUnavailable, got %v", err)
	require.Len(t, repo.createIDs, 1, "the row must have been inserted before the copy")
	assert.Equal(t, 1, repo.deleteCalls, "the half-created row must be removed")
	assert.Empty(t, repo.Items)
}

func TestImage_Create_UploadErrorRemovesRow(t *testing.T) {
	media := &fakeMediaStorage{uploadErr: errors.New("storage is down")}
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newImageTestService(repo, media, nil, fetcher)

	input := validInput()
	input.Images = imageInputs("https://pics.example/image")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a failed image upload must surface ErrServiceUnavailable, got %v", err)
	require.Len(t, repo.createIDs, 1, "the row must have been inserted before the upload")
	assert.Equal(t, 1, repo.deleteCalls, "the inserted row must be removed")
	assert.Empty(t, repo.Items, "no orphan row may survive a failed image upload")
	require.Len(t, media.uploadKeys, 1, "the image upload must be attempted once")
}

func TestImage_Create_SaveFailureCleansNewObjects(t *testing.T) {
	pending := imageTestPendingKey("jpg")
	media := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: fetchTestJPEG,
		echoBase:    coverTestPublicBaseURL,
	}
	fetcher := &fakeFetcher{data: fetchTestPNG, mime: "image/png"}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	repo.UpdateErr = errors.New("database is down")
	svc := newImageTestService(repo, media, nil, fetcher)

	input := validInput()
	input.Images = imageInputs(pending, "https://pics.example/image")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err, "a failed image URL save must fail the create")
	assert.Nil(t, created)
	require.Len(t, media.copyDst, 1, "the pending object must have been copied before the save")
	require.Len(t, media.uploadKeys, 1, "the link must have been uploaded before the save")
	assert.Contains(t, media.deleteKeys, media.copyDst[0],
		"the new copy must be deleted when saving its URL fails")
	assert.Contains(t, media.deleteKeys, media.uploadKeys[0],
		"the new upload must be deleted through media storage when saving its URL fails")
	assert.NotContains(t, media.deleteKeys, pending,
		"the pending object must stay so the editor can retry")
	assert.Equal(t, 1, repo.deleteCalls, "the inserted row must be removed")
	assert.Empty(t, repo.Items)
}

func TestImage_Create_SaveFailureAfterLinkUploadDeletesUploadedKey(t *testing.T) {
	media := &fakeMediaStorage{echoBase: coverTestPublicBaseURL}
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	repo.UpdateErr = errors.New("database is down")
	svc := newImageTestService(repo, media, nil, fetcher)

	input := validInput()
	input.Images = imageInputs("https://pics.example/image")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err, "a failed image URL save must fail the create")
	assert.Nil(t, created)
	require.Len(t, media.uploadKeys, 1, "the link must have been uploaded before the save")
	assert.Contains(t, media.deleteKeys, media.uploadKeys[0],
		"the uploaded link object must be deleted through media storage after a save failure")
	assert.Equal(t, 1, repo.deleteCalls, "the inserted row must be removed")
	assert.Empty(t, repo.Items, "no orphan row may survive a failed image URL save")
}

func TestImage_Update_KeepCurrent(t *testing.T) {
	media := &fakeMediaStorage{}
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)
	ctx := context.Background()

	slug := "image-article"
	old1 := coverTestPublicBaseURL + "/images/" + slug + "-aaaaaaaa.jpg"
	old2 := coverTestPublicBaseURL + "/images/" + slug + "-bbbbbbbb.png"
	seedImageArticle(repo, slug, []string{old1, old2})

	input := validInput()
	input.Images = imageInputs(old2, old1)

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, []string{old2, old1}, updated.ImageURLs, "kept images must stay in the requested order")
	assert.Equal(t, []string{old2, old1}, repo.Items[seededID(repo, slug)].ImageURLs)
	assert.Empty(t, media.inspectKeys, "keeping images must not touch storage")
	assert.Empty(t, media.copySrc)
	assert.Empty(t, media.deleteKeys, "keeping images must delete nothing")
	assert.Empty(t, media.uploadKeys)
	assert.Empty(t, fetcher.calls)
}

func TestImage_Update_NilImagesKeepsExisting(t *testing.T) {
	media := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	old := []string{coverTestPublicBaseURL + "/images/" + slug + "-aaaaaaaa.jpg"}
	seedImageArticle(repo, slug, old)

	updated, err := svc.Update(ctx, slug, validInput())

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, old, updated.ImageURLs, "an update without images must keep the existing list")
	assert.Empty(t, media.inspectKeys)
	assert.Empty(t, media.deleteKeys)
}

func TestImage_Update_KeepNeedsNothing(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)
	ctx := context.Background()

	slug := "image-article"
	old := []string{
		coverTestPublicBaseURL + "/images/" + slug + "-aaaaaaaa.jpg",
		coverTestPublicBaseURL + "/images/" + slug + "-bbbbbbbb.png",
	}
	seedImageArticle(repo, slug, old)

	input := validInput()
	input.Images = imageInputs(old[0], old[1])

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, old, updated.ImageURLs, "kept images need no storage at all")
}

func TestImage_Update_FullReplaceOrderAndCleanup(t *testing.T) {
	pending := imageTestPendingKey("jpg")
	media := &fakeMediaStorage{
		inspectSize: 200,
		inspectHead: fetchTestJPEG,
		echoBase:    coverTestPublicBaseURL,
	}
	fetcher := &fakeFetcher{data: fetchTestPNG, mime: "image/png"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)
	ctx := context.Background()

	slug := "image-article"
	oldKey := "images/" + slug + "-aaaaaaaa.jpg"
	droppedKey := "images/" + slug + "-bbbbbbbb.png"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	droppedURL := coverTestPublicBaseURL + "/" + droppedKey
	seedImageArticle(repo, slug, []string{droppedURL, oldURL})

	link := "https://pics.example/shot"
	input := validInput()
	input.Images = imageInputs(pending, oldURL, link)

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.Len(t, media.copyDst, 1)
	require.Len(t, media.uploadKeys, 1)
	copyURL, uploadURL := coverTestPublicBaseURL+"/"+media.copyDst[0], coverTestPublicBaseURL+"/"+media.uploadKeys[0]
	require.Equal(t, []string{copyURL, oldURL, uploadURL}, updated.ImageURLs,
		"the saved ImageURLs must follow the request order exactly: pending, kept, external")
	assert.Equal(t, updated.ImageURLs, repo.Items[seededID(repo, slug)].ImageURLs)
	assertImageDstKey(t, media.copyDst[0], slug, "jpg")
	assertImageDstKey(t, media.uploadKeys[0], slug, "png")
	assert.Contains(t, media.deleteKeys, pending, "the pending object must be deleted after the save")
	assert.Contains(t, media.deleteKeys, droppedKey, "the dropped image must be deleted after the save")
	assert.NotContains(t, media.deleteKeys, oldKey, "the kept image must survive")
}

func TestImage_Update_ClearWithEmpty(t *testing.T) {
	media := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	key1 := "images/" + slug + "-aaaaaaaa.jpg"
	key2 := "images/" + slug + "-bbbbbbbb.png"
	seedImageArticle(repo, slug, []string{
		coverTestPublicBaseURL + "/" + key1,
		coverTestPublicBaseURL + "/" + key2,
	})

	input := validInput()
	input.Images = imageInputs()

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Empty(t, updated.ImageURLs, "empty Images must clear the list")
	assert.Empty(t, repo.Items[seededID(repo, slug)].ImageURLs)
	assert.ElementsMatch(t, []string{key1, key2}, media.deleteKeys,
		"clearing must delete all previously owned images")
}

func TestImage_Update_RejectsNonPhotoStorageURL(t *testing.T) {
	slug := "image-article"
	currentURL := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
	tests := []struct {
		name string
		raw  string
	}{
		{"videos key", coverTestPublicBaseURL + "/videos/x-12345678.mp4"},
		{"ad format key", coverTestPublicBaseURL + "/ad-formats/x-12345678.png"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{}
			fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, media, nil, fetcher)
			ctx := context.Background()

			seedImageArticle(repo, slug, []string{currentURL})

			input := validInput()
			input.Images = imageInputs(tt.raw)

			updated, err := svc.Update(ctx, slug, input)

			require.Error(t, err)
			assert.Nil(t, updated)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, media.inspectKeys)
			assert.Empty(t, media.deleteKeys, "a rejected URL must delete nothing")
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, fetcher.calls)
			assert.Equal(t, []string{currentURL}, repo.Items[seededID(repo, slug)].ImageURLs,
				"the stored images must stay untouched")
		})
	}
}

func TestImage_Update_RejectedBeforeStorage(t *testing.T) {
	hex32 := "0123456789abcdef0123456789abcdef"
	link := "https://pics.example/a"
	tests := []struct {
		name   string
		images func(current []string) []string
	}{
		{"eleven items", func([]string) []string { return imageTestElevenKeys() }},
		{"duplicate pending", func([]string) []string {
			return []string{imageTestPendingKey("jpg"), imageTestPendingKey("jpg")}
		}},
		{"duplicate kept", func(current []string) []string {
			return []string{current[0], current[0]}
		}},
		{"duplicate links", func([]string) []string { return []string{link, link} }},
		{"bad pending shape", func([]string) []string {
			return []string{"pending/images/" + hex32 + ".mp4"}
		}},
		{"empty string", func([]string) []string { return []string{""} }},
		{"non-url text", func([]string) []string { return []string{"not a image"} }},
		{"video storage url", func([]string) []string {
			return []string{coverTestPublicBaseURL + "/videos/other-12345678.mp4"}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{inspectSize: 8, inspectHead: fetchTestJPEG}
			fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, media, nil, fetcher)
			ctx := context.Background()

			slug := "image-article"
			current := []string{coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"}
			seedImageArticle(repo, slug, current)

			input := validInput()
			input.Images = imageInputs(tt.images(current)...)

			updated, err := svc.Update(ctx, slug, input)

			require.Error(t, err)
			assert.Nil(t, updated)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, media.inspectKeys, "a rejected image list must not reach storage")
			assert.Empty(t, media.copySrc)
			assert.Empty(t, media.deleteKeys, "a rejected image list must delete nothing")
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, fetcher.calls)
			assert.Equal(t, current, repo.Items[seededID(repo, slug)].ImageURLs,
				"the stored images must stay untouched")
		})
	}
}

func TestImage_Update_PendingNotFoundDeletesNothing(t *testing.T) {
	media := &fakeMediaStorage{inspectErr: errs.ErrObjectNotFound}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	oldURL := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
	seedImageArticle(repo, slug, []string{oldURL})
	pending := imageTestPendingKey("jpg")

	input := validInput()
	input.Images = imageInputs(pending)

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "a missing pending object must be invalid, got %v", err)
	assert.Equal(t, []string{pending}, media.inspectKeys)
	assert.Empty(t, media.deleteKeys, "a missing object must not be deleted")
	assert.Empty(t, media.copySrc, "a missing object must not be copied")
	assert.Equal(t, []string{oldURL}, repo.Items[seededID(repo, slug)].ImageURLs,
		"the stored images must stay untouched")
}

func TestImage_Update_PendingOversizedDeletesPending(t *testing.T) {
	pending := imageTestPendingKey("jpg")
	media := &fakeMediaStorage{
		inspectSize: int64(MaxCoverBytes) + 1,
		inspectHead: fetchTestJPEG,
	}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	oldURL := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
	seedImageArticle(repo, slug, []string{oldURL})

	input := validInput()
	input.Images = imageInputs(pending)

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Equal(t, []string{pending}, media.deleteKeys,
		"an oversized pending object must be deleted right away")
	assert.Empty(t, media.copySrc)
	assert.Equal(t, []string{oldURL}, repo.Items[seededID(repo, slug)].ImageURLs,
		"the stored images must stay untouched")
}

func TestImage_Update_PendingBadSignatureDeletesPending(t *testing.T) {
	tests := []struct {
		name string
		key  string
		head []byte
	}{
		{"plain text as jpg", imageTestPendingKey("jpg"), []byte("hello world, not an image")},
		{"png as jpg", imageTestPendingKey("jpg"), fetchTestPNG},
		{"jpeg as png", imageTestPendingKey("png"), fetchTestJPEG},
		{"short input", imageTestPendingKey("jpg"), []byte{0x00, 0x01}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{inspectSize: int64(len(tt.head)), inspectHead: tt.head}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
			ctx := context.Background()

			slug := "image-article"
			oldURL := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
			seedImageArticle(repo, slug, []string{oldURL})

			input := validInput()
			input.Images = imageInputs(tt.key)

			updated, err := svc.Update(ctx, slug, input)

			require.Error(t, err)
			assert.Nil(t, updated)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Equal(t, []string{tt.key}, media.deleteKeys,
				"an invalid pending object must be deleted right away")
			assert.Empty(t, media.copySrc, "bad content must not be copied")
			assert.Equal(t, []string{oldURL}, repo.Items[seededID(repo, slug)].ImageURLs,
				"the stored images must stay untouched")
		})
	}
}

func TestImage_Update_PendingInspectErrorDeletesNothing(t *testing.T) {
	media := &fakeMediaStorage{inspectErr: errors.New("r2 is down")}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	oldURL := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
	seedImageArticle(repo, slug, []string{oldURL})
	pending := imageTestPendingKey("jpg")

	input := validInput()
	input.Images = imageInputs(pending)

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a storage outage must surface ErrServiceUnavailable, got %v", err)
	assert.Empty(t, media.deleteKeys, "a storage outage must delete nothing")
	assert.Equal(t, []string{oldURL}, repo.Items[seededID(repo, slug)].ImageURLs,
		"the stored images must stay untouched")
}

func TestImage_Update_SaveFailureKeepsOld(t *testing.T) {
	pending := imageTestPendingKey("jpg")
	media := &fakeMediaStorage{
		inspectSize: 200,
		inspectHead: fetchTestJPEG,
		echoBase:    coverTestPublicBaseURL,
	}
	fetcher := &fakeFetcher{data: fetchTestPNG, mime: "image/png"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)
	ctx := context.Background()

	slug := "image-article"
	oldKey := "images/" + slug + "-aaaaaaaa.jpg"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedImageArticle(repo, slug, []string{oldURL})
	repo.UpdateErr = errors.New("database is down")

	input := validInput()
	input.Images = imageInputs(pending, "https://pics.example/shot")

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	require.Len(t, media.copyDst, 1, "the new copy must have been written before the save")
	require.Len(t, media.uploadKeys, 1, "the new upload must have been written before the save")
	assert.Contains(t, media.deleteKeys, media.copyDst[0], "the new copy must be deleted")
	assert.Contains(t, media.deleteKeys, media.uploadKeys[0], "the new upload must be deleted")
	assert.NotContains(t, media.deleteKeys, oldKey, "the old image must survive a failed update")
	assert.NotContains(t, media.deleteKeys, pending, "the pending object must stay so the editor can retry")
	assert.Equal(t, []string{oldURL}, repo.Items[seededID(repo, slug)].ImageURLs,
		"the stored images must stay untouched")
}

func TestImage_Update_CopyErrorKeepsOld(t *testing.T) {
	pending := imageTestPendingKey("jpg")
	media := &fakeMediaStorage{
		inspectSize: 200,
		inspectHead: fetchTestJPEG,
		copyErr:     errors.New("copy failed"),
	}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	oldKey := "images/" + slug + "-abcdef12.jpg"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedImageArticle(repo, slug, []string{oldURL})

	input := validInput()
	input.Images = imageInputs(pending)

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a copy failure must surface ErrServiceUnavailable, got %v", err)
	require.Len(t, media.copySrc, 1, "the pending object must have been copied before the failure")
	assert.Equal(t, pending, media.copySrc[0])
	assert.NotContains(t, media.deleteKeys, oldKey, "the old image must survive a failed copy")
	assert.NotContains(t, media.deleteKeys, pending, "a failed copy must delete nothing")
	assert.Equal(t, []string{oldURL}, repo.Items[seededID(repo, slug)].ImageURLs,
		"the stored images must stay untouched")
}

func TestImage_Update_UploadErrorKeepsOld(t *testing.T) {
	media := &fakeMediaStorage{uploadErr: errors.New("storage is down")}
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)
	ctx := context.Background()

	slug := "image-article"
	oldURL := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
	seedImageArticle(repo, slug, []string{oldURL})

	input := validInput()
	input.Images = imageInputs("https://pics.example/image")

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"an upload failure must surface ErrServiceUnavailable, got %v", err)
	require.Len(t, media.uploadKeys, 1, "the image upload must be attempted once")
	assert.Empty(t, media.deleteKeys, "a failed upload stores nothing to clean up")
	assert.Equal(t, []string{oldURL}, repo.Items[seededID(repo, slug)].ImageURLs,
		"the stored images must stay untouched")
}

func TestImage_Delete_RemovesOwnedImages(t *testing.T) {
	media := &fakeMediaStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	key1 := "images/" + slug + "-aaaaaaaa.jpg"
	key2 := "images/" + slug + "-bbbbbbbb.png"
	seeded := seedImageArticle(repo.StubRepo, slug, []string{
		coverTestPublicBaseURL + "/" + key1,
		coverTestPublicBaseURL + "/" + key2,
	})

	err := svc.Delete(ctx, seeded.Slug)

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{key1, key2}, media.deleteKeys,
		"deleting the article must delete every owned image")
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestImage_Delete_StorageErrorStillSucceeds(t *testing.T) {
	media := &fakeMediaStorage{deleteErr: errors.New("r2 is down")}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	key := "images/" + slug + "-abcdef12.jpg"
	seeded := seedImageArticle(repo.StubRepo, slug, []string{coverTestPublicBaseURL + "/" + key})

	err := svc.Delete(ctx, seeded.Slug)

	require.NoError(t, err, "a image cleanup failure must not fail the article deletion")
	assert.Equal(t, []string{key}, media.deleteKeys)
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestImage_Delete_SkipsNotOwned(t *testing.T) {
	media := &fakeMediaStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	ownedKey := "images/" + slug + "-abcdef12.jpg"
	seeded := seedImageArticle(repo.StubRepo, slug, []string{
		coverTestPublicBaseURL + "/" + ownedKey,
		"https://other.example/pic.jpg",
		coverTestPublicBaseURL + "/covers/shared.jpg",
	})

	err := svc.Delete(ctx, seeded.Slug)

	require.NoError(t, err)
	assert.Equal(t, []string{ownedKey}, media.deleteKeys,
		"only URLs under publicBaseURL + /images/ are owned")
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestImage_Delete_NoImagesNoStorageCall(t *testing.T) {
	media := &fakeMediaStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	seeded := seedImageArticle(repo.StubRepo, "image-article", nil)

	err := svc.Delete(ctx, seeded.Slug)

	require.NoError(t, err)
	assert.Empty(t, media.deleteKeys, "deleting an article without images must not touch storage")
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestImage_Delete_NoMediaWithOwnedImagesSucceeds(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)
	ctx := context.Background()

	slug := "image-article"
	seeded := seedImageArticle(repo, slug, []string{
		coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg",
	})

	var err error

	require.NotPanics(t, func() {
		err = svc.Delete(ctx, seeded.Slug)
	}, "deleting owned images without media storage must not panic")
	require.NoError(t, err)
	assert.NotContains(t, repo.Items, seeded.ID)
}

// --- Home feed and hero: published home selection without "featured" ---
// ListHomeFeed shares ListPublished pagination (page/limit validation, limit+1
// probe); GetHero returns (nil, nil) when no hero exists.

// homeFeedStub is a NewsRepository double with scripted home feed and hero.
type homeFeedStub struct {
	*testsupport.StubRepo
	homeItems  []*models.News
	homeErr    error
	lastHome   models.ListFilter
	heroItem   *models.News
	heroErr    error
	heroCalled bool
	heroLang   models.Lang
}

// ListHomeFeed records the filter and returns the scripted window.
func (r *homeFeedStub) ListHomeFeed(_ context.Context, filter models.ListFilter) ([]*models.News, error) {
	r.lastHome = filter
	if r.homeErr != nil {
		return nil, r.homeErr
	}

	items := r.homeItems
	offset := filter.Offset
	if offset > len(items) {
		offset = len(items)
	}
	end := offset + filter.Limit
	if end > len(items) {
		end = len(items)
	}

	return items[offset:end], nil
}

// GetHero records the call and the requested language, and returns the scripted hero.
func (r *homeFeedStub) GetHero(_ context.Context, lang models.Lang) (*models.News, error) {
	r.heroCalled = true
	r.heroLang = lang
	if r.heroErr != nil {
		return nil, r.heroErr
	}

	return r.heroItem, nil
}

func newHomeFeedService(homeItems []*models.News) (*NewsService, *homeFeedStub) {
	repo := &homeFeedStub{StubRepo: testsupport.NewStubRepo(), homeItems: homeItems}
	svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)

	return svc, repo
}

func TestListHomeFeed_ValidatesPagination(t *testing.T) {
	tests := []struct {
		name  string
		page  int
		limit int
	}{
		{"zero page", 0, 10},
		{"negative page", -1, 10},
		{"zero limit", 1, 0},
		{"negative limit", 1, -1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, _ := newHomeFeedService(nil)

			_, err := svc.ListHomeFeed(context.Background(), tt.page, tt.limit, "")

			require.Error(t, err)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
		})
	}
}

func TestListHomeFeed_ClampsLimitToMax(t *testing.T) {
	svc, repo := newHomeFeedService(nil)

	result, err := svc.ListHomeFeed(context.Background(), 1, 100000, "")

	require.NoError(t, err)
	assert.Equal(t, MaxPageLimit, result.Limit)
	assert.Equal(t, MaxPageLimit+1, repo.lastHome.Limit)
	assert.Equal(t, 0, repo.lastHome.Offset)
}

func TestListHomeFeed_RequestsExtraRowForNextPage(t *testing.T) {
	tests := []struct {
		name       string
		page       int
		limit      int
		wantLimit  int
		wantOffset int
	}{
		{"first page", 1, 10, 11, 0},
		{"second page", 2, 5, 6, 5},
		{"clamped limit later page", 3, 100000, MaxPageLimit + 1, 2 * MaxPageLimit},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newHomeFeedService(nil)

			result, err := svc.ListHomeFeed(context.Background(), tt.page, tt.limit, "")

			require.NoError(t, err)
			assert.Equal(t, tt.wantLimit, repo.lastHome.Limit,
				"the repository must receive one extra row to detect a next page")
			assert.Equal(t, tt.wantOffset, repo.lastHome.Offset)
			assert.False(t, result.HasMore, "an empty home feed has no next page")
		})
	}
}

func TestListHomeFeed_TrimsExtraRowAndSetsHasMore(t *testing.T) {
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)
	var items []*models.News
	for i := 0; i < 3; i++ {
		publishedAt := base.Add(time.Duration(i) * time.Hour)
		items = append(items, &models.News{
			ID:          uuid.New(),
			Slug:        fmt.Sprintf("home-%d", i),
			Category:    models.CategoryAnalytics,
			Title:       fmt.Sprintf("home-%d", i),
			Status:      models.StatusPublished,
			PublishedAt: &publishedAt,
		})
	}
	svc, _ := newHomeFeedService(items)

	result, err := svc.ListHomeFeed(context.Background(), 1, 2, "")

	require.NoError(t, err)
	require.Len(t, result.Items, 2, "the extra probe row must be trimmed from the result")
	assert.True(t, result.HasMore, "three home rows with limit 2 must report a next page")
	assert.Equal(t, 1, result.Page)
	assert.Equal(t, 2, result.Limit)
}

func TestListHomeFeed_HasMoreFalseWhenFittingInLimit(t *testing.T) {
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)
	publishedAt := base
	svc, _ := newHomeFeedService([]*models.News{{
		ID:          uuid.New(),
		Slug:        "only-home",
		Category:    models.CategoryAnalytics,
		Title:       "only-home",
		Status:      models.StatusPublished,
		PublishedAt: &publishedAt,
	}})

	result, err := svc.ListHomeFeed(context.Background(), 1, 2, "")

	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	assert.False(t, result.HasMore)
}

func TestListHomeFeed_RepoFailurePropagatesAndLogs(t *testing.T) {
	cause := errors.New("db is down")
	inner := testsupport.NewStubRepo()
	handler := &captureHandler{}
	repo := &homeFeedStub{StubRepo: inner, homeErr: cause}
	svc := NewNewsService(repo, slog.New(handler), nil, nil, "", nil, nil, nil, nil)

	_, err := svc.ListHomeFeed(context.Background(), 1, 10, "")

	require.Error(t, err)
	assert.True(t, errors.Is(err, cause), "the repository cause must be preserved, got %v", err)
	assert.True(t, handler.hasFC("newsService_ListHomeFeed"),
		"expected a log record carrying the fc identifier")
}

func TestGetHero_ReturnsHero(t *testing.T) {
	publishedAt := time.Now().UTC()
	want := &models.News{
		ID:          uuid.New(),
		Slug:        "site-hero",
		Category:    models.CategoryAnalytics,
		Title:       "site-hero",
		Status:      models.StatusPublished,
		Hero:        true,
		PublishedAt: &publishedAt,
	}
	repo := &homeFeedStub{StubRepo: testsupport.NewStubRepo(), heroItem: want}
	svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)

	got, err := svc.GetHero(context.Background(), "")

	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, want.Slug, got.Slug)
	assert.True(t, repo.heroCalled, "GetHero must reach the repository")
}

func TestGetHero_ReturnsNilWhenNone(t *testing.T) {
	repo := &homeFeedStub{StubRepo: testsupport.NewStubRepo(), heroErr: errs.ErrNewsNotFound}
	handler := &captureHandler{}
	svc := NewNewsService(repo, slog.New(handler), nil, nil, "", nil, nil, nil, nil)

	got, err := svc.GetHero(context.Background(), "")

	require.NoError(t, err, "a missing hero is an expected outcome, not an error")
	assert.Nil(t, got, "no hero must return (nil, nil)")
	assert.True(t, repo.heroCalled)
	assert.Zero(t, countErrorRecords(handler),
		"a missing hero must not be logged as an error")
}

func TestGetHero_WrapsRepositoryError(t *testing.T) {
	cause := errors.New("db is down")
	repo := &homeFeedStub{StubRepo: testsupport.NewStubRepo(), heroErr: cause}
	handler := &captureHandler{}
	svc := NewNewsService(repo, slog.New(handler), nil, nil, "", nil, nil, nil, nil)

	got, err := svc.GetHero(context.Background(), "")

	require.Error(t, err)
	assert.Nil(t, got)
	assert.True(t, errors.Is(err, cause), "the repository cause must be preserved, got %v", err)
	assert.False(t, errors.Is(err, errs.ErrNewsNotFound),
		"an infrastructure failure must not be reported as a missing hero")
	assert.True(t, handler.hasFC("newsService_GetHero"),
		"expected a log record carrying the fc identifier")
}

// --- Scheduled publication ---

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

// --- SEO tags and photo credits ---

func TestSeoValidationLimits(t *testing.T) {
	assert.Equal(t, 300, MaxMetaDescriptionLen)
	assert.Equal(t, 10, MaxTags)
	assert.Equal(t, 40, MaxTagLen)
	assert.Equal(t, 300, MaxCaptionLen)
	assert.Equal(t, 100, MaxAuthorLen)
}

func TestValidateNews_TrimsSeoAndCoverCreditFields(t *testing.T) {
	input := validSeoInput()
	input.Title = "  Новина  "
	input.MetaDescription = "  SEO-опис статті  "
	input.Tags = []string{" NASA ", "", "  ", "nasa", "Космос", " космос ", "Інше"}
	input.CoverCaption = "  Підпис обкладинки  "
	input.CoverAuthor = "  Автор обкладинки  "

	require.NoError(t, validateNews(&input))
	assert.Equal(t, "Новина", input.Title)
	assert.Equal(t, "SEO-опис статті", input.MetaDescription)
	assert.Equal(t, []string{"NASA", "Космос", "Інше"}, input.Tags,
		"tags must be trimmed, empty ones dropped and case-insensitive duplicates dropped")
	assert.Equal(t, "Підпис обкладинки", input.CoverCaption)
	assert.Equal(t, "Автор обкладинки", input.CoverAuthor)
}

func TestValidateNews_MetaDescriptionLimit(t *testing.T) {
	tests := []struct {
		name      string
		meta      string
		wantField string
	}{
		{"empty", "", ""},
		{"exactly 300 runes", strings.Repeat("ж", 300), ""},
		{"301 multibyte runes", strings.Repeat("ж", 301), "meta_description"},
		{"301 single-byte runes", strings.Repeat("a", 301), "meta_description"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := validSeoInput()
			input.MetaDescription = tt.meta

			err := validateNews(&input)

			if tt.wantField == "" {
				require.NoError(t, err)
				assert.Equal(t, tt.meta, input.MetaDescription)

				return
			}
			require.Error(t, err)
			assert.Equal(t, tt.wantField, seoValidationField(t, err))
		})
	}
}

func TestValidateNews_NormalizesTags(t *testing.T) {
	tests := []struct {
		name string
		tags []string
		want []string
	}{
		{"trims and drops empty", []string{" a ", " ", "b"}, []string{"a", "b"}},
		{
			"case-insensitive duplicates keep the first spelling",
			[]string{" nAsA ", "nasa", "NASA", "Космос", "космос"},
			[]string{"nAsA", "Космос"},
		},
		{"no tags", nil, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := validSeoInput()
			input.Tags = tt.tags

			require.NoError(t, validateNews(&input))
			if len(tt.want) == 0 {
				assert.Empty(t, input.Tags)
			} else {
				assert.Equal(t, tt.want, input.Tags)
			}
		})
	}
}

func TestValidateNews_RejectsInvalidTags(t *testing.T) {
	tests := []struct {
		name      string
		tags      []string
		wantField string
	}{
		{"hash", []string{"bad#tag"}, "tags"},
		{"comma", []string{"bad,tag"}, "tags"},
		{"41 runes", []string{strings.Repeat("ж", 41)}, "tags"},
		{"11 tags", seoTags(11), "tags"},
		{"40 runes is allowed", []string{strings.Repeat("ж", 40)}, ""},
		{"10 tags is allowed", seoTags(10), ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := validSeoInput()
			input.Tags = tt.tags

			err := validateNews(&input)

			if tt.wantField == "" {
				require.NoError(t, err)

				return
			}
			require.Error(t, err)
			assert.Equal(t, tt.wantField, seoValidationField(t, err))
		})
	}
}

func TestValidateNews_CoverCaptionAndAuthorLimits(t *testing.T) {
	tests := []struct {
		name      string
		caption   string
		author    string
		wantField string
	}{
		{"caption of 300 runes is allowed", strings.Repeat("ж", 300), "", ""},
		{"caption of 301 runes is rejected", strings.Repeat("ж", 301), "", "cover_caption"},
		{"author of 100 runes is allowed", "", strings.Repeat("Ж", 100), ""},
		{"author of 101 runes is rejected", "", strings.Repeat("Ж", 101), "cover_author"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := validSeoInput()
			input.CoverCaption = tt.caption
			input.CoverAuthor = tt.author

			err := validateNews(&input)

			if tt.wantField == "" {
				require.NoError(t, err)

				return
			}
			require.Error(t, err)
			assert.Equal(t, tt.wantField, seoValidationField(t, err))
		})
	}
}

func TestValidateNews_ImageCaptionAndAuthorLimits(t *testing.T) {
	tests := []struct {
		name      string
		caption   string
		author    string
		wantField string
	}{
		{"caption of 300 runes is allowed", strings.Repeat("ж", 300), "", ""},
		{"caption of 301 runes is rejected", strings.Repeat("ж", 301), "", "images"},
		{"author of 100 runes is allowed", "", strings.Repeat("Ж", 100), ""},
		{"author of 101 runes is rejected", "", strings.Repeat("Ж", 101), "images"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := validSeoInput()
			input.Images = []ImageInput{{
				URL:     "https://pics.example/one.jpg",
				Caption: tt.caption,
				Author:  tt.author,
			}}

			err := validateNews(&input)

			if tt.wantField == "" {
				require.NoError(t, err)

				return
			}
			require.Error(t, err)
			assert.Equal(t, tt.wantField, seoValidationField(t, err))
		})
	}
}

func TestCreateAndUpdate_RejectInvalidSeoAndCreditFields(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*NewsInput)
		field  string
	}{
		{"long meta description", func(in *NewsInput) { in.MetaDescription = strings.Repeat("ж", 301) }, "meta_description"},
		{"tag with hash", func(in *NewsInput) { in.Tags = []string{"bad#tag"} }, "tags"},
		{"tag with comma", func(in *NewsInput) { in.Tags = []string{"bad,tag"} }, "tags"},
		{"long tag", func(in *NewsInput) { in.Tags = []string{strings.Repeat("ж", 41)} }, "tags"},
		{"too many tags", func(in *NewsInput) { in.Tags = seoTags(11) }, "tags"},
		{"long cover caption", func(in *NewsInput) { in.CoverCaption = strings.Repeat("ж", 301) }, "cover_caption"},
		{"long cover author", func(in *NewsInput) { in.CoverAuthor = strings.Repeat("Ж", 101) }, "cover_author"},
		{"long image caption", func(in *NewsInput) { in.Images[0].Caption = strings.Repeat("ж", 301) }, "images"},
		{"long image author", func(in *NewsInput) { in.Images[0].Author = strings.Repeat("Ж", 101) }, "images"},
	}

	for _, operation := range []string{"create", "update"} {
		t.Run(operation, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					ctx := context.Background()
					media := &fakeMediaStorage{
						inspectSize: 100,
						inspectHead: fetchTestJPEG,
						copyURL:     coverTestPublicBaseURL + "/images/one-aaaaaaaa.jpg",
						uploadURL:   coverTestPublicBaseURL + "/images/two-bbbbbbbb.jpg",
					}
					fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
					repo := testsupport.NewStubRepo()
					svc := newImageTestService(repo, media, &fakeImageStorage{}, fetcher)

					input := validInput()
					if operation == "create" {
						input.Images = []ImageInput{{URL: imageTestPendingKey("jpg")}}
					} else {
						current := "https://pics.example/current.jpg"
						seedImageArticle(repo, "article", []string{current})
						input.Images = []ImageInput{{URL: current}}
					}
					tt.mutate(&input)

					var err error
					if operation == "create" {
						_, err = svc.Create(ctx, input)
					} else {
						_, err = svc.Update(ctx, "article", input)
					}

					require.Error(t, err)
					assert.Equal(t, tt.field, seoValidationField(t, err))
				})
			}
		})
	}
}

func TestCreate_PersistsSeoAndCoverCreditFields(t *testing.T) {
	svc, repo := newTestService()

	input := validInput()
	input.MetaDescription = "  SEO-опис статті  "
	input.Tags = []string{" NASA ", "nasa", "Космос"}
	input.CoverCaption = "  Підпис обкладинки  "
	input.CoverAuthor = "  Автор обкладинки  "

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, "SEO-опис статті", created.MetaDescription)
	assert.Equal(t, []string{"NASA", "Космос"}, created.Tags)
	assert.Equal(t, "Підпис обкладинки", created.CoverCaption)
	assert.Equal(t, "Автор обкладинки", created.CoverAuthor)

	stored, ok := repo.Items[created.ID]
	require.True(t, ok)
	assert.Equal(t, created.MetaDescription, stored.MetaDescription)
	assert.Equal(t, created.Tags, stored.Tags)
	assert.Equal(t, created.CoverCaption, stored.CoverCaption)
	assert.Equal(t, created.CoverAuthor, stored.CoverAuthor)
}

func TestUpdate_PersistsSeoAndCoverCreditFields(t *testing.T) {
	svc, repo := newTestService()
	ctx := context.Background()

	created, err := svc.Create(ctx, validInput())
	require.NoError(t, err)

	input := validInput()
	input.MetaDescription = "  Новий SEO-опис  "
	input.Tags = []string{" Економіка ", "", "економіка", "Політика"}
	input.CoverCaption = "  Новий підпис  "
	input.CoverAuthor = "  Новий автор  "

	updated, err := svc.Update(ctx, created.Slug, input)

	require.NoError(t, err)
	assert.Equal(t, "Новий SEO-опис", updated.MetaDescription)
	assert.Equal(t, []string{"Економіка", "Політика"}, updated.Tags)
	assert.Equal(t, "Новий підпис", updated.CoverCaption)
	assert.Equal(t, "Новий автор", updated.CoverAuthor)

	stored := repo.Items[created.ID]
	assert.Equal(t, updated.MetaDescription, stored.MetaDescription)
	assert.Equal(t, updated.Tags, stored.Tags)
	assert.Equal(t, updated.CoverCaption, stored.CoverCaption)
	assert.Equal(t, updated.CoverAuthor, stored.CoverAuthor)
}

func TestCreate_ImageCaptionsAndAuthorsFollowStoredImageOrder(t *testing.T) {
	media := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: fetchTestJPEG,
		copyURL:     coverTestPublicBaseURL + "/images/one-aaaaaaaa.jpg",
		uploadURL:   coverTestPublicBaseURL + "/images/two-bbbbbbbb.jpg",
	}
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)

	input := validInput()
	input.Images = []ImageInput{
		{URL: imageTestPendingKey("jpg"), Caption: "  Перше зображення  ", Author: "  Автор першого  "},
		{URL: "https://pics.example/shot", Caption: "Друге зображення", Author: "Автор другого"},
	}

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.Len(t, created.ImageURLs, 2)
	assert.Equal(t, []string{media.copyURL, media.uploadURL}, created.ImageURLs)
	assert.Equal(t, []string{"Перше зображення", "Друге зображення"}, created.ImageCaptions,
		"captions must follow the stored image URLs in order")
	assert.Equal(t, []string{"Автор першого", "Автор другого"}, created.ImageAuthors,
		"authors must follow the stored image URLs in order")

	stored := repo.Items[created.ID]
	assert.Equal(t, created.ImageURLs, stored.ImageURLs)
	assert.Equal(t, created.ImageCaptions, stored.ImageCaptions)
	assert.Equal(t, created.ImageAuthors, stored.ImageAuthors)
}

func TestUpdate_ImageCaptionsAndAuthorsAreReplacedInOrder(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc, repo := newTestService()
	old := []string{
		coverTestPublicBaseURL + "/images/article-aaaaaaaa.jpg",
		coverTestPublicBaseURL + "/images/article-bbbbbbbb.jpg",
	}
	seedImageArticle(repo, "article", old)

	input := validInput()
	input.Images = []ImageInput{
		{URL: old[1], Caption: "Друге", Author: "Автор другого"},
		{URL: old[0], Caption: "Перше", Author: "Автор першого"},
	}

	updated, err := svc.Update(context.Background(), "article", input)

	require.NoError(t, err)
	assert.Equal(t, []string{old[1], old[0]}, updated.ImageURLs)
	assert.Equal(t, []string{"Друге", "Перше"}, updated.ImageCaptions)
	assert.Equal(t, []string{"Автор другого", "Автор першого"}, updated.ImageAuthors)

	stored := repo.Items[seededID(repo, "article")]
	assert.Equal(t, updated.ImageCaptions, stored.ImageCaptions)
	assert.Equal(t, updated.ImageAuthors, stored.ImageAuthors)
}

func TestUpdate_NilImagesKeepsCurrentCaptionsAndAuthors(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc, repo := newTestService()
	old := []string{"https://pics.example/one.jpg", "https://pics.example/two.jpg"}
	seedImageArticle(repo, "article", old)
	seeded := repo.Items[seededID(repo, "article")]
	seeded.ImageCaptions = []string{"Перше", "Друге"}
	seeded.ImageAuthors = []string{"Автор першого", "Автор другого"}

	updated, err := svc.Update(context.Background(), "article", validInput())

	require.NoError(t, err)
	assert.Equal(t, old, updated.ImageURLs)
	assert.Equal(t, []string{"Перше", "Друге"}, updated.ImageCaptions,
		"an omitted Images key must keep the existing captions")
	assert.Equal(t, []string{"Автор першого", "Автор другого"}, updated.ImageAuthors,
		"an omitted Images key must keep the existing authors")

	stored := repo.Items[seeded.ID]
	assert.Equal(t, old, stored.ImageURLs)
	assert.Equal(t, []string{"Перше", "Друге"}, stored.ImageCaptions)
	assert.Equal(t, []string{"Автор першого", "Автор другого"}, stored.ImageAuthors)
}

func TestSaveTranslation_NormalizesNewFields(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewStubRepo()
	article := seedTranslatedArticle(repo, "article", string(models.LangUA))
	article.ImageURLs = []string{"https://pics.example/one.jpg", "https://pics.example/two.jpg"}
	store := newFakeNewsTranslationStore()
	svc := newsTranslationService(repo, store, nil)

	got, err := svc.SaveTranslation(ctx, "article", "ru", models.TranslationText{
		Title:           "  Новий заголовок  ",
		Description:     "  Новий опис  ",
		Text:            "  Новий текст  ",
		MetaDescription: "  SEO переклад  ",
		Tags:            []string{" NASA ", "", "nasa", "Космос"},
		CoverCaption:    "  Обкладинка перекладу  ",
		ImageCaptions:   []string{"  Перше  ", "  Друге  "},
	})

	want := models.TranslationText{
		Title:           "Новий заголовок",
		Description:     "Новий опис",
		Text:            "<p>Новий текст</p>",
		MetaDescription: "SEO переклад",
		Tags:            []string{"NASA", "Космос"},
		CoverCaption:    "Обкладинка перекладу",
		ImageCaptions:   []string{"Перше", "Друге"},
	}
	require.NoError(t, err)
	require.Len(t, store.saves, 1)
	assert.Equal(t, article.ID, store.saves[0].newsID)
	assert.Equal(t, models.LangRU, store.saves[0].lang)
	assert.Equal(t, want, store.saves[0].text, "the normalized fields must reach the store")
	require.Contains(t, got.Translations, models.LangRU)
	assert.Equal(t, want, got.Translations[models.LangRU].TranslationText)
}

func TestSaveTranslation_RejectsImageCaptionsLengthMismatch(t *testing.T) {
	tests := []struct {
		name     string
		captions []string
	}{
		{"nil captions with images", nil},
		{"fewer captions than images", []string{"Перше"}},
		{"more captions than images", []string{"Перше", "Друге", "Третє"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			article := seedTranslatedArticle(repo, "article", string(models.LangUA))
			article.ImageURLs = []string{"https://pics.example/one.jpg", "https://pics.example/two.jpg"}
			store := newFakeNewsTranslationStore()
			svc := newsTranslationService(repo, store, nil)

			_, err := svc.SaveTranslation(context.Background(), "article", "ru", models.TranslationText{
				Title:         "Заголовок",
				ImageCaptions: tt.captions,
			})

			require.Error(t, err)
			assert.Equal(t, "image_captions", seoValidationField(t, err))
			assert.Empty(t, store.saves, "a mismatched caption list must not reach the store")
		})
	}
}

// --- Translations ---

func TestNewsService_Create_DefaultsLanguageAndNotifiesOnce(t *testing.T) {
	repo := testsupport.NewStubRepo()
	notifier := &countingNotifier{}
	svc := newsTranslationService(repo, nil, notifier)

	created, err := svc.Create(context.Background(), validInput())

	require.NoError(t, err)
	assert.Equal(t, string(models.LangUA), created.Language)
	require.Contains(t, repo.Items, created.ID)
	assert.Equal(t, string(models.LangUA), repo.Items[created.ID].Language)
	assert.Equal(t, 1, notifier.calls, "a successful create must wake the translator once")
}

func TestNewsService_Create_RejectsInvalidLanguage(t *testing.T) {
	tests := []struct {
		name     string
		language string
	}{
		{"unsupported code", "de"},
		{"uppercase code", "UK"},
		{"garbage", "not-a-language"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			notifier := &countingNotifier{}
			svc := newsTranslationService(repo, nil, notifier)
			input := validInput()
			input.Language = tt.language

			_, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Zero(t, repo.CreateCalls, "an invalid language must never reach the repository")
			assert.Zero(t, notifier.calls)
		})
	}
}

func TestNewsService_Create_AcceptsAllSiteLanguagesWithoutNotifier(t *testing.T) {
	for _, lang := range models.Langs {
		t.Run(string(lang), func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)
			input := validInput()
			input.Language = string(lang)

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			assert.Equal(t, string(lang), created.Language)
		})
	}
}

func TestNewsService_Update_NotifiesAfterSuccessfulSave(t *testing.T) {
	repo := testsupport.NewStubRepo()
	notifier := &countingNotifier{}
	svc := newsTranslationService(repo, nil, notifier)
	created, err := svc.Create(context.Background(), validInput())
	require.NoError(t, err)
	notifier.calls = 0

	input := validInput()
	input.Language = string(models.LangUA)
	_, err = svc.Update(context.Background(), created.Slug, input)

	require.NoError(t, err)
	assert.Equal(t, 1, notifier.calls, "a successful save must wake the translator once")
}

func TestNewsService_Update_InvalidLanguageDoesNotNotify(t *testing.T) {
	repo := testsupport.NewStubRepo()
	notifier := &countingNotifier{}
	svc := newsTranslationService(repo, nil, notifier)
	created, err := svc.Create(context.Background(), validInput())
	require.NoError(t, err)
	notifier.calls = 0

	input := validInput()
	input.Language = "de"
	_, err = svc.Update(context.Background(), created.Slug, input)

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput))
	assert.Zero(t, notifier.calls)
}

func TestNewsService_PublicReads_ForwardLanguageToRepository(t *testing.T) {
	tests := []struct {
		name    string
		lang    string
		want    models.Lang
		invalid bool
	}{
		{"empty defaults to uk", "", models.LangUA, false},
		{"russian", "ru", models.LangRU, false},
		{"english", "en", models.LangEN, false},
		{"unsupported", "de", "", true},
		{"uppercase", "UK", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			repo := &langRecordingRepo{StubRepo: testsupport.NewStubRepo()}
			svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)
			published := seedTranslatedArticle(repo.StubRepo, "public-article", string(models.LangUA))

			calls := map[string]func() error{
				"list": func() error {
					_, err := svc.ListPublished(ctx, 1, 10, "", tt.lang)

					return err
				},
				"home": func() error {
					_, err := svc.ListHomeFeed(ctx, 1, 10, tt.lang)

					return err
				},
				"hero": func() error {
					_, err := svc.GetHero(ctx, tt.lang)

					return err
				},
				"search": func() error {
					_, err := svc.SearchPublished(ctx, "публікація", tt.lang, 7)

					return err
				},
				"detail": func() error {
					_, err := svc.GetPublishedBySlug(ctx, published.Slug, tt.lang)

					return err
				},
			}
			for name, call := range calls {
				t.Run(name, func(t *testing.T) {
					err := call()
					if tt.invalid {
						require.Error(t, err)
						assert.True(t, errors.Is(err, errs.ErrInvalidInput),
							"an unknown language must be invalid input, got %v", err)

						return
					}
					require.NoError(t, err)
				})
			}

			if tt.invalid {
				assert.Zero(t, repo.publishedCalls)
				assert.Zero(t, repo.homeCalls)
				assert.Zero(t, repo.heroCalls)
				assert.Zero(t, repo.searchCalls)
				assert.Zero(t, repo.localizedCalls)
			} else {
				assert.Equal(t, tt.want, repo.LastPublishedFilter.Lang)
				assert.Equal(t, tt.want, repo.LastHomeFeedFilter.Lang)
				assert.Equal(t, tt.want, repo.LastHeroLang)
				assert.Equal(t, tt.want, repo.LastSearchLang)
				assert.Equal(t, tt.want, repo.LastLocalizedLang)
			}
		})
	}
}

func TestNewsService_GetPublishedBySlug_UsesLocalizedReadAndHidesDrafts(t *testing.T) {
	ctx := context.Background()
	repo := &langRecordingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)
	seedTranslatedArticle(repo.StubRepo, "article", string(models.LangUA))

	got, err := svc.GetPublishedBySlug(ctx, "article", "ru")

	require.NoError(t, err)
	require.NotNil(t, got)
	assert.NotZero(t, repo.localizedCalls, "the localized repository read must be used")

	draft := seedTranslatedArticle(repo.StubRepo, "draft", string(models.LangUA))
	draft.Status = models.StatusDraft
	_, err = svc.GetPublishedBySlug(ctx, "draft", "ru")
	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "a draft must stay hidden, got %v", err)
}

func TestNewsService_AdminReads_AttachTranslationsFromOneQuery(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewStubRepo()
	first := seedTranslatedArticle(repo, "first", string(models.LangUA))
	second := seedTranslatedArticle(repo, "second", string(models.LangUA))
	store := newFakeNewsTranslationStore()
	store.rows[first.ID] = map[models.Lang]*models.Translation{
		models.LangRU: {
			Lang:            models.LangRU,
			TranslationText: models.TranslationText{Title: "Перший переклад"},
			Status:          models.TranslationDone,
			Manual:          true,
		},
	}
	svc := newsTranslationService(repo, store, nil)

	got, err := svc.GetBySlug(ctx, "first")
	require.NoError(t, err)
	require.Contains(t, got.Translations, models.LangRU)
	assert.Equal(t, "Перший переклад", got.Translations[models.LangRU].Title)

	result, err := svc.List(ctx, 1, 20, "", "")
	require.NoError(t, err)
	require.Len(t, result.Items, 2)
	assert.Equal(t, 2, store.listCalls, "detail and list each load translations once")
	require.Len(t, store.lastListIDs, 2, "one query must cover the whole page")
	assert.Contains(t, store.lastListIDs, first.ID)
	assert.Contains(t, store.lastListIDs, second.ID)
	for _, item := range result.Items {
		if item.ID == first.ID {
			require.Contains(t, item.Translations, models.LangRU)
		} else {
			assert.Empty(t, item.Translations)
		}
	}
}

func TestNewsService_AdminReads_WithoutTranslationStoreKeepTranslationsNil(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewStubRepo()
	seedTranslatedArticle(repo, "article", string(models.LangUA))
	svc := NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)

	got, err := svc.GetBySlug(ctx, "article")
	require.NoError(t, err)
	assert.Nil(t, got.Translations)

	result, err := svc.List(ctx, 1, 20, "", "")
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	assert.Nil(t, result.Items[0].Translations)
}

func TestNewsService_SaveTranslation_Validation(t *testing.T) {
	tests := []struct {
		name     string
		slug     string
		lang     string
		original string
		text     models.TranslationText
	}{
		{"empty title", "article", "ru", "ua", models.TranslationText{Description: "Опис", Text: "Текст"}},
		{"blank title", "article", "ru", "ua", models.TranslationText{Title: "   ", Text: "Текст"}},
		{"invalid language", "article", "de", "ua", models.TranslationText{Title: "Заголовок"}},
		{"uppercase language", "article", "UA", "ua", models.TranslationText{Title: "Заголовок"}},
		{"original language", "article", "ua", "ua", models.TranslationText{Title: "Заголовок"}},
		{"original english", "article", "en", "en", models.TranslationText{Title: "Заголовок"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			seedTranslatedArticle(repo, "article", tt.original)
			store := newFakeNewsTranslationStore()
			svc := newsTranslationService(repo, store, nil)

			_, err := svc.SaveTranslation(context.Background(), tt.slug, tt.lang, tt.text)

			require.Error(t, err)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, store.saves, "an invalid translation must not reach the store")
		})
	}
}

func TestNewsService_SaveTranslation_UnknownSlug(t *testing.T) {
	repo := testsupport.NewStubRepo()
	store := newFakeNewsTranslationStore()
	svc := newsTranslationService(repo, store, nil)

	_, err := svc.SaveTranslation(context.Background(), "missing", "ru", models.TranslationText{Title: "Заголовок"})

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
	assert.Empty(t, store.saves)
}

func TestNewsService_SaveTranslation_StoresTrimmedTextAndReturnsArticle(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewStubRepo()
	article := seedTranslatedArticle(repo, "article", string(models.LangUA))
	store := newFakeNewsTranslationStore()
	svc := newsTranslationService(repo, store, nil)

	got, err := svc.SaveTranslation(ctx, "article", "ru", models.TranslationText{
		Title:       "  Новий заголовок  ",
		Description: "  Новий опис  ",
		Text:        "  Новий текст  ",
	})

	require.NoError(t, err)
	require.Len(t, store.saves, 1)
	assert.Equal(t, article.ID, store.saves[0].newsID)
	assert.Equal(t, models.LangRU, store.saves[0].lang)
	assert.Equal(t, models.TranslationText{
		Title:         "Новий заголовок",
		Description:   "Новий опис",
		Text:          "<p>Новий текст</p>",
		Tags:          []string{},
		ImageCaptions: []string{},
	}, store.saves[0].text)
	require.Contains(t, got.Translations, models.LangRU)
	translation := got.Translations[models.LangRU]
	assert.Equal(t, "Новий заголовок", translation.Title)
	assert.Equal(t, models.TranslationDone, translation.Status)
	assert.True(t, translation.Manual)
}

func TestNewsService_Retranslate_ValidatesAndQueues(t *testing.T) {
	t.Run("invalid language is rejected", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedTranslatedArticle(repo, "article", string(models.LangUA))
		store := newFakeNewsTranslationStore()
		svc := newsTranslationService(repo, store, nil)

		_, err := svc.Retranslate(context.Background(), "article", "de")

		require.Error(t, err)
		assert.True(t, errors.Is(err, errs.ErrInvalidInput))
		assert.Empty(t, store.retranslates)
	})

	t.Run("original language is rejected", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedTranslatedArticle(repo, "article", string(models.LangEN))
		store := newFakeNewsTranslationStore()
		svc := newsTranslationService(repo, store, nil)

		_, err := svc.Retranslate(context.Background(), "article", "en")

		require.Error(t, err)
		assert.True(t, errors.Is(err, errs.ErrInvalidInput))
		assert.Empty(t, store.retranslates)
	})

	t.Run("unknown slug is not found", func(t *testing.T) {
		store := newFakeNewsTranslationStore()
		svc := newsTranslationService(testsupport.NewStubRepo(), store, nil)

		_, err := svc.Retranslate(context.Background(), "missing", "ru")

		require.Error(t, err)
		assert.True(t, errors.Is(err, errs.ErrNewsNotFound))
		assert.Empty(t, store.retranslates)
	})

	t.Run("queues translation, notifies and returns the article", func(t *testing.T) {
		ctx := context.Background()
		repo := testsupport.NewStubRepo()
		article := seedTranslatedArticle(repo, "article", string(models.LangUA))
		store := newFakeNewsTranslationStore()
		store.rows[article.ID] = map[models.Lang]*models.Translation{
			models.LangRU: {Lang: models.LangRU, Status: models.TranslationDone, Manual: true},
		}
		notifier := &countingNotifier{}
		svc := newsTranslationService(repo, store, notifier)

		got, err := svc.Retranslate(ctx, "article", "ru")

		require.NoError(t, err)
		require.Len(t, store.retranslates, 1)
		assert.Equal(t, article.ID, store.retranslates[0].newsID)
		assert.Equal(t, models.LangRU, store.retranslates[0].lang)
		assert.Equal(t, 1, notifier.calls)
		require.Contains(t, got.Translations, models.LangRU)
		assert.Equal(t, models.TranslationPending, got.Translations[models.LangRU].Status)
		assert.False(t, got.Translations[models.LangRU].Manual)
	})
}

// --- Public reads: published list and detail ---

func TestListPublished_ReturnsOnlyPublishedArticles(t *testing.T) {
	svc, _ := newTestService()
	ctx := context.Background()

	draft, err := svc.Create(ctx, validInput())
	require.NoError(t, err)
	require.Equal(t, models.StatusDraft, draft.Status)

	published := createPublished(t, svc, "Перша публікація")

	result, err := svc.ListPublished(ctx, 1, 10, "", "")
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	assert.Equal(t, published.Slug, result.Items[0].Slug)
	assert.NotEqual(t, draft.Slug, result.Items[0].Slug, "drafts must never reach the public list")
	assert.Equal(t, 1, result.Page)
	assert.Equal(t, 10, result.Limit)
}

func TestListPublished_Validation(t *testing.T) {
	tests := []struct {
		name  string
		page  int
		limit int
	}{
		{"zero page", 0, 10},
		{"negative page", -1, 10},
		{"zero limit", 1, 0},
		{"negative limit", 1, -1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newTestService()

			_, err := svc.ListPublished(context.Background(), tt.page, tt.limit, "", "")

			require.Error(t, err)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Equal(t, models.ListFilter{}, repo.LastPublishedFilter,
				"invalid pagination must not reach the repository")
		})
	}
}

func TestListPublished_ClampsLimitToMax(t *testing.T) {
	svc, repo := newTestService()

	result, err := svc.ListPublished(context.Background(), 3, 100000, "", "")
	require.NoError(t, err)

	assert.Equal(t, MaxPageLimit, result.Limit)
	assert.Equal(t, 3, result.Page)
	assert.Equal(t, MaxPageLimit+1, repo.LastPublishedFilter.Limit)
	assert.Equal(t, 2*MaxPageLimit, repo.LastPublishedFilter.Offset)
	assert.Nil(t, repo.LastPublishedFilter.Status, "the public list must not let callers choose a status")
}

func TestListPublished_RepoFailurePropagatesAndLogs(t *testing.T) {
	cause := errors.New("db is down")
	svc, repo, handler := newPublicTestService()
	repo.ListPublishedErr = cause

	_, err := svc.ListPublished(context.Background(), 1, 10, "", "")

	require.Error(t, err)
	assert.True(t, errors.Is(err, cause), "the repository cause must be preserved, got %v", err)
	assert.True(t, handler.hasFC("newsService_ListPublished"),
		"expected a log record carrying the fc identifier")
}

func TestGetPublishedBySlug_ReturnsPublishedArticle(t *testing.T) {
	svc, _, _ := newPublicTestService()
	published := createPublished(t, svc, "Опублікована стаття")
	detail := requirePublishedDetail(t, svc)

	got, err := detail.GetPublishedBySlug(context.Background(), published.Slug, "")

	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, published.Slug, got.Slug)
	assert.Equal(t, models.StatusPublished, got.Status)
	assert.Equal(t, published.Text, got.Text)
}

func TestGetPublishedBySlug_RejectsDraft(t *testing.T) {
	svc, _, _ := newPublicTestService()
	draft, err := svc.Create(context.Background(), validInput())
	require.NoError(t, err)
	require.Equal(t, models.StatusDraft, draft.Status)
	detail := requirePublishedDetail(t, svc)

	got, err := detail.GetPublishedBySlug(context.Background(), draft.Slug, "")

	require.Error(t, err)
	assert.Nil(t, got, "a draft must not be returned to the public site")
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
}

func TestGetPublishedBySlug_WrapsRepositoryError(t *testing.T) {
	cause := errors.New("db is down")
	svc, repo, handler := newPublicTestService()
	repo.GetErr = cause
	detail := requirePublishedDetail(t, svc)

	got, err := detail.GetPublishedBySlug(context.Background(), "any-article", "")

	require.Error(t, err)
	assert.Nil(t, got)
	assert.True(t, errors.Is(err, cause), "the repository cause must be preserved, got %v", err)
	assert.False(t, errors.Is(err, errs.ErrNewsNotFound),
		"an infrastructure failure must not be reported as a missing article")
	assert.True(t, handler.hasFC("newsService_GetPublishedBySlug"),
		"expected a log record carrying the fc identifier")
}

// --- Search ---

func TestSearchPublished_EmptyQueryReturnsEmptyList(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{"empty string", ""},
		{"spaces only", "   "},
		{"mixed whitespace", "\t\n "},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &searchFakeRepo{}
			svc := newSearchTestService(repo)

			result, err := svc.SearchPublished(context.Background(), tt.query, "", 7)

			require.NoError(t, err, "a blank query must not be an error: live suggestions clear the field")
			require.NotNil(t, result)
			require.NotNil(t, result.Items, "items must be a non-nil empty slice, not null JSON")
			assert.Empty(t, result.Items)
			assert.Equal(t, 0, repo.searchCalls, "a blank query must not reach the repository")
		})
	}
}

func TestSearchPublished_TrimsQuery(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  string
	}{
		{"surrounding spaces", "  уряд  ", "уряд"},
		{"leading tab", "\tбюджет", "бюджет"},
		{"trailing newline", "спорт\n", "спорт"},
		{"inner spaces preserved", "  уряд схвалив  ", "уряд схвалив"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &searchFakeRepo{}
			svc := newSearchTestService(repo)

			_, err := svc.SearchPublished(context.Background(), tt.query, "", 7)

			require.NoError(t, err)
			assert.Equal(t, 1, repo.searchCalls, "a non-blank query must reach the repository once")
			assert.Equal(t, tt.want, repo.lastQuery, "the repository must receive the trimmed query")
		})
	}
}

func TestSearchPublished_ClampsLimitAboveMax(t *testing.T) {
	repo := &searchFakeRepo{}
	svc := newSearchTestService(repo)

	result, err := svc.SearchPublished(context.Background(), "уряд", "", 99)

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, 20, repo.lastLimit, "a limit above the search maximum must be clamped to 20")
	assert.Equal(t, 20, result.Limit)
}

func TestSearchPublished_RejectsBadLimit(t *testing.T) {
	tests := []struct {
		name  string
		limit int
	}{
		{"zero", 0},
		{"negative", -3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &searchFakeRepo{}
			svc := newSearchTestService(repo)

			_, err := svc.SearchPublished(context.Background(), "уряд", "", tt.limit)

			require.Error(t, err)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Equal(t, 0, repo.searchCalls, "an invalid limit must not reach the repository")
		})
	}
}

func TestSearchPublished_RejectsQueryOverMaxLen(t *testing.T) {
	// Tags are up to 40 characters and a tag click searches for it, so the cap fits a whole tag.
	require.Equal(t, 40, MaxSearchQueryLen)
	require.Equal(t, MaxTagLen, MaxSearchQueryLen)

	t.Run("one rune over the limit is rejected", func(t *testing.T) {
		repo := &searchFakeRepo{}
		svc := newSearchTestService(repo)

		// Ukrainian letters are multi-byte: this proves the cap counts runes, not bytes.
		query := strings.Repeat("я", MaxSearchQueryLen+1)

		_, err := svc.SearchPublished(context.Background(), query, "", 7)

		require.Error(t, err)
		assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
		assert.Equal(t, 0, repo.searchCalls, "an over-long query must not reach the repository")
	})

	t.Run("exactly the limit is accepted", func(t *testing.T) {
		repo := &searchFakeRepo{}
		svc := newSearchTestService(repo)

		query := strings.Repeat("я", MaxSearchQueryLen)

		_, err := svc.SearchPublished(context.Background(), query, "", 7)

		require.NoError(t, err, "a query of exactly MaxSearchQueryLen runes is within the cap")
		assert.Equal(t, 1, repo.searchCalls)
	})
}

func TestSearchPublished_OrdersAndShapesResult(t *testing.T) {
	newer := &models.News{
		ID:     uuid.New(),
		Slug:   "novyi-biudzhet",
		Title:  "Уряд схвалив новий бюджет",
		Status: models.StatusPublished,
	}
	older := &models.News{
		ID:     uuid.New(),
		Slug:   "staryi-biudzhet",
		Title:  "Бюджет минулого року",
		Status: models.StatusPublished,
	}
	items := []*models.News{newer, older}

	tests := []struct {
		name      string
		limit     int
		wantLimit int
	}{
		{"echoes limit", 5, 5},
		{"echoes clamped limit", 99, 20},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &searchFakeRepo{items: items}
			svc := newSearchTestService(repo)

			result, err := svc.SearchPublished(context.Background(), "бюджет", "", tt.limit)

			require.NoError(t, err)
			require.NotNil(t, result)
			require.Len(t, result.Items, 2)
			assert.Equal(t, newer, result.Items[0], "the repository order must be preserved, newest first")
			assert.Equal(t, older, result.Items[1])
			assert.Equal(t, 1, result.Page, "search is a single page of suggestions")
			assert.Equal(t, tt.wantLimit, result.Limit)
			assert.Equal(t, tt.wantLimit, repo.lastLimit, "the repository must receive the resolved limit")
		})
	}
}

func TestSearchPublished_ReturnsNonNilItemsWhenRepoReturnsNil(t *testing.T) {
	repo := &searchFakeRepo{items: nil}
	svc := newSearchTestService(repo)

	result, err := svc.SearchPublished(context.Background(), "нічого", "", 7)

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.NotNil(t, result.Items, "items must stay non-nil so the JSON envelope carries []")
	assert.Empty(t, result.Items)
}

func TestSearchPublished_RejectsMalformedQuery(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{"invalid UTF-8", "\xff\xfe"},
		{"NUL byte", "а\u0000б"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &searchFakeRepo{}
			svc := newSearchTestService(repo)

			_, err := svc.SearchPublished(context.Background(), tt.query, "", 7)

			require.Error(t, err)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput),
				"a query that cannot be sent to PostgreSQL must be a validation error, got %v", err)
			assert.Equal(t, 0, repo.searchCalls,
				"a malformed query must never reach the repository")
		})
	}
}

func TestSearchPublished_PropagatesRepoError(t *testing.T) {
	cause := errors.New("db is down")
	repo := &searchFakeRepo{searchErr: cause}
	svc := newSearchTestService(repo)

	_, err := svc.SearchPublished(context.Background(), "уряд", "", 7)

	require.Error(t, err)
	assert.True(t, errors.Is(err, cause), "the repository cause must survive wrapping, got %v", err)
	assert.False(t, errors.Is(err, errs.ErrInvalidInput),
		"a repository failure is not a validation failure")
}

// --- Media sniffing ---

// TestSniffVideo_DetectsSupportedVideoTypes pins that ISO BMFF bytes (ftyp at
// offset 4) map onto video/mp4, EBML magic maps onto video/webm, and that
// images, text, empty and truncated inputs are not mistaken for video.
func TestSniffVideo_DetectsSupportedVideoTypes(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want string
	}{
		{
			name: "mp4 isom",
			data: []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x00, 0x00},
			want: "video/mp4",
		},
		{
			name: "mp4 mp42",
			data: []byte{0x00, 0x00, 0x00, 0x20, 'f', 't', 'y', 'p', 'm', 'p', '4', '2', 0x00, 0x00, 0x00, 0x00},
			want: "video/mp4",
		},
		{
			name: "webm",
			data: []byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F, 0x42, 0x86, 0x81, 0x01, 0x42, 0xF7, 0x81, 0x01},
			want: "video/webm",
		},
		{
			name: "png is not video",
			data: []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D},
			want: "",
		},
		{
			name: "jpeg is not video",
			data: []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01},
			want: "",
		},
		{
			name: "plain text is not video",
			data: []byte("just some plain text, not a video at all"),
			want: "",
		},
		{
			name: "empty input",
			data: []byte{},
			want: "",
		},
		{
			name: "nil input",
			data: nil,
			want: "",
		},
		{
			name: "shorter than ftyp window",
			data: []byte{0x00, 0x00, 0x00},
			want: "",
		},
		{
			name: "shorter than ebml magic",
			data: []byte{0x1A, 0x45, 0xDF},
			want: "",
		},
		{
			name: "short text",
			data: []byte("short"),
			want: "",
		},
		{
			name: "seven bytes are not enough",
			data: []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y'},
			want: "",
		},
		{
			name: "ftyp at offset zero is not mp4",
			data: []byte{'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x00, 0x00},
			want: "",
		},
		{
			name: "ftyp at offset five is not mp4",
			data: []byte{0x00, 0x00, 0x00, 0x00, 0x00, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, sniffVideo(tt.data))
		})
	}
}

// --- WebP conversion: every new photo goes through the image processor ---
// The fake processor records exactly which bytes were converted; the storage
// fakes prove that only the converted bytes are stored under a .webp key.

func TestService_Create_ProcessorStoresUploadedCoverAsWebP(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/converted.webp"}
	repo := testsupport.NewStubRepo()
	uploaded := append([]byte(nil), fetchTestJPEG...)
	processor := &fakeImageProcessor{output: coverTestWEBP}
	svc := webPTestService(repo, storage, nil, nil, processor)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        bytes.NewReader(uploaded),
		Filename:    "source.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(uploaded)),
	}

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, processor.inputs, 1, "the uploaded cover must be converted exactly once")
	assert.Equal(t, uploaded, processor.inputs[0])
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], created.Slug, "webp",
		"a converted cover must be stored under a .webp key")
	assert.Equal(t, []string{"image/webp"}, storage.uploadTypes)
	assert.Equal(t, coverTestWEBP, storage.uploadBody, "only the converted bytes may be stored")
	assert.Equal(t, storage.uploadURL, created.CoverURL)
	assert.Equal(t, storage.uploadURL, repo.Items[created.ID].CoverURL,
		"the converted cover URL must be persisted on the article")
}

func TestService_Create_ProcessorConvertsPastedCover(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/fetched.webp"}
	repo := testsupport.NewStubRepo()
	fetched := append([]byte(nil), fetchTestPNG...)
	fetcher := &fakeFetcher{data: fetched, mime: "image/png"}
	processor := &fakeImageProcessor{output: coverTestWEBP}
	svc := webPTestService(repo, storage, nil, fetcher, processor)

	input := validInput()
	input.CoverURL = "https://pics.example/pasted-cover"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, fetcher.calls, 1, "the pasted cover must be fetched")
	require.Len(t, processor.inputs, 1, "the fetched cover bytes must be converted")
	assert.Equal(t, fetched, processor.inputs[0])
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], created.Slug, "webp")
	assert.Equal(t, []string{"image/webp"}, storage.uploadTypes)
	assert.Equal(t, coverTestWEBP, storage.uploadBody)
	assert.Equal(t, storage.uploadURL, created.CoverURL)
}

func TestImage_Create_ProcessorConvertsPendingUploadWithoutCopy(t *testing.T) {
	pending := imageTestPendingKey("jpg")
	media := &fakeMediaStorage{
		inspectSize:  int64(len(fetchTestJPEG)),
		inspectHead:  fetchTestJPEG,
		downloadData: fetchTestJPEG,
		uploadURL:    coverTestPublicBaseURL + "/images/converted.webp",
	}
	repo := testsupport.NewStubRepo()
	processor := &fakeImageProcessor{output: coverTestWEBP}
	svc := webPTestService(repo, nil, media, nil, processor)

	input := validInput()
	input.Images = imageInputs(pending)

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	assert.Equal(t, []string{pending}, media.inspectKeys, "the pending upload must still be inspected")
	require.Len(t, media.downloadKeys, 1, "the pending object must be downloaded for conversion")
	assert.Equal(t, pending, media.downloadKeys[0])
	require.Len(t, media.downloadMax, 1)
	assert.Equal(t, int64(MaxCoverBytes), media.downloadMax[0],
		"the download must be capped with the cover byte limit")
	require.Len(t, processor.inputs, 1)
	assert.Equal(t, fetchTestJPEG, processor.inputs[0])
	require.Len(t, media.uploadKeys, 1)
	assertImageDstKey(t, media.uploadKeys[0], created.Slug, "webp")
	assert.Equal(t, []string{"image/webp"}, media.uploadTypes)
	assert.Equal(t, coverTestWEBP, media.uploadBody)
	assert.Empty(t, media.copySrc, "gallery images must be uploaded, never copied")
	assert.Empty(t, media.copyDst)
	assert.Equal(t, []string{media.uploadURL}, created.ImageURLs)
	assert.Equal(t, []string{pending}, media.deleteKeys,
		"the pending object must be deleted after a successful save")
}

func TestImage_Create_ProcessorConvertsFetchedImageLink(t *testing.T) {
	media := &fakeMediaStorage{uploadURL: coverTestPublicBaseURL + "/images/linked.webp"}
	fetched := append([]byte(nil), fetchTestPNG...)
	fetcher := &fakeFetcher{data: fetched, mime: "image/png"}
	repo := testsupport.NewStubRepo()
	processor := &fakeImageProcessor{output: coverTestWEBP}
	svc := webPTestService(repo, nil, media, fetcher, processor)

	input := validInput()
	input.Images = imageInputs("https://pics.example/shot")

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, fetcher.calls, 1)
	require.Len(t, processor.inputs, 1)
	assert.Equal(t, fetched, processor.inputs[0])
	assert.Empty(t, media.downloadKeys, "a pasted link is fetched, not downloaded from storage")
	require.Len(t, media.uploadKeys, 1)
	assertImageDstKey(t, media.uploadKeys[0], created.Slug, "webp")
	assert.Equal(t, []string{"image/webp"}, media.uploadTypes)
	assert.Equal(t, coverTestWEBP, media.uploadBody)
	assert.Empty(t, media.copySrc)
	assert.Equal(t, []string{media.uploadURL}, created.ImageURLs)
}

func TestImage_Update_ProcessorSkipsKeptImages(t *testing.T) {
	media := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	processor := &fakeImageProcessor{output: coverTestWEBP}
	svc := webPTestService(repo, nil, media, nil, processor)

	const slug = "image-article"
	old := []string{coverTestPublicBaseURL + "/images/" + slug + "-aaaaaaaa.jpg"}
	seedImageArticle(repo, slug, old)

	input := validInput()
	input.Images = imageInputs(old[0])

	updated, err := svc.Update(context.Background(), slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, old, updated.ImageURLs)
	assert.Empty(t, processor.inputs, "a kept image must not be converted")
	assert.Empty(t, media.inspectKeys)
	assert.Empty(t, media.downloadKeys)
	assert.Empty(t, media.uploadKeys)
	assert.Empty(t, media.copySrc)
	assert.Empty(t, media.deleteKeys)
}

func TestService_Create_ProcessorFailureIsFieldScopedAndWritesNothing(t *testing.T) {
	tests := []struct {
		name  string
		field string
		build func(repo *testsupport.StubRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage)
	}{
		{
			name:  "cover file",
			field: "cover",
			build: func(repo *testsupport.StubRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage) {
				storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/x.webp"}
				input := validInput()
				input.Cover = &CoverUpload{
					Body:        bytes.NewReader(fetchTestJPEG),
					Filename:    "x.jpg",
					ContentType: "image/jpeg",
					Size:        int64(len(fetchTestJPEG)),
				}

				return webPTestService(repo, storage, nil, nil, processor), input, storage, &fakeMediaStorage{}
			},
		},
		{
			name:  "pasted cover link",
			field: "cover_url",
			build: func(repo *testsupport.StubRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage) {
				storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/x.webp"}
				fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
				input := validInput()
				input.CoverURL = "https://pics.example/pasted"

				return webPTestService(repo, storage, nil, fetcher, processor), input, storage, &fakeMediaStorage{}
			},
		},
		{
			name:  "gallery image link",
			field: "images",
			build: func(repo *testsupport.StubRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage) {
				media := &fakeMediaStorage{uploadURL: coverTestPublicBaseURL + "/images/x.webp"}
				fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
				input := validInput()
				input.Images = imageInputs("https://pics.example/shot")

				return webPTestService(repo, nil, media, fetcher, processor), input, &fakeImageStorage{}, media
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			processor := &fakeImageProcessor{err: fmt.Errorf("decode: %w", imgconverter.ErrUnsupportedImage)}
			svc, input, storage, media := tt.build(repo, processor)

			created, err := svc.Create(context.Background(), input)

			requireValidationField(t, err, tt.field)
			assert.Nil(t, created)
			assert.NotEmpty(t, processor.inputs, "the failing bytes must reach the processor")
			assert.Empty(t, storage.uploadKeys, "a conversion failure must not upload a cover")
			assert.Empty(t, media.uploadKeys, "a conversion failure must not upload an image")
			assert.Empty(t, media.copySrc)
			assert.Zero(t, repo.CreateCalls, "a conversion failure must abort before the row is written")
			assert.Empty(t, repo.Items)
		})
	}
}

func TestService_Update_ProcessorFailureIsFieldScopedAndLeavesArticleUnchanged(t *testing.T) {
	const slug = "webp-article"
	tests := []struct {
		name  string
		field string
		seed  func(repo *testsupport.StubRepo)
		build func(repo *updateCountingRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage)
	}{
		{
			name:  "cover file",
			field: "cover",
			seed: func(repo *testsupport.StubRepo) {
				seedCoverArticle(repo, slug, coverTestPublicBaseURL+"/covers/old.jpg")
			},
			build: func(repo *updateCountingRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage) {
				storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/new.webp"}
				input := validInput()
				input.Cover = &CoverUpload{
					Body:        bytes.NewReader(fetchTestJPEG),
					Filename:    "x.jpg",
					ContentType: "image/jpeg",
					Size:        int64(len(fetchTestJPEG)),
				}

				return webPTestService(repo, storage, nil, nil, processor), input, storage, &fakeMediaStorage{}
			},
		},
		{
			name:  "pasted cover link",
			field: "cover_url",
			seed: func(repo *testsupport.StubRepo) {
				seedCoverArticle(repo, slug, coverTestPublicBaseURL+"/covers/old.jpg")
			},
			build: func(repo *updateCountingRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage) {
				storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/new.webp"}
				fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
				input := validInput()
				input.CoverURL = "https://pics.example/new-cover"

				return webPTestService(repo, storage, nil, fetcher, processor), input, storage, &fakeMediaStorage{}
			},
		},
		{
			name:  "gallery image link",
			field: "images",
			seed: func(repo *testsupport.StubRepo) {
				seedImageArticle(repo, slug, []string{
					coverTestPublicBaseURL + "/images/" + slug + "-aaaaaaaa.jpg",
				})
			},
			build: func(repo *updateCountingRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage) {
				media := &fakeMediaStorage{uploadURL: coverTestPublicBaseURL + "/images/new.webp"}
				fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
				input := validInput()
				input.Images = imageInputs("https://pics.example/shot")

				return webPTestService(repo, nil, media, fetcher, processor), input, &fakeImageStorage{}, media
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
			tt.seed(repo.StubRepo)
			id := seededID(repo.StubRepo, slug)
			require.NotEqual(t, uuid.Nil, id)
			before := *repo.Items[id]
			processor := &fakeImageProcessor{err: fmt.Errorf("decode: %w", imgconverter.ErrUnsupportedImage)}
			svc, input, storage, media := tt.build(repo, processor)

			updated, err := svc.Update(context.Background(), slug, input)

			requireValidationField(t, err, tt.field)
			assert.Nil(t, updated)
			assert.NotEmpty(t, processor.inputs, "the failing bytes must reach the processor")
			assert.Empty(t, storage.uploadKeys)
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, media.copySrc)
			assert.Zero(t, repo.updateCalls, "a conversion failure must not write the repository")
			assert.Equal(t, before.CoverURL, repo.Items[id].CoverURL, "the stored cover must stay unchanged")
			assert.Equal(t, before.ImageURLs, repo.Items[id].ImageURLs, "the stored images must stay unchanged")
		})
	}
}

type processorDownloadFailureCase struct {
	name        string
	downloadErr error
	check       func(t *testing.T, err error)
}

func processorDownloadFailureCases() []processorDownloadFailureCase {
	return []processorDownloadFailureCase{
		{
			name:        "object not found",
			downloadErr: errs.ErrObjectNotFound,
			check: func(t *testing.T, err error) {
				requireValidationField(t, err, "images")
			},
		},
		{
			name:        "object grew past the size cap",
			downloadErr: errs.ErrPayloadTooLarge,
			check: func(t *testing.T, err error) {
				requireValidationField(t, err, "images")
			},
		},
		{
			name:        "storage outage",
			downloadErr: errors.New("r2 is down"),
			check: func(t *testing.T, err error) {
				require.Error(t, err)
				assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
					"a download outage must surface ErrServiceUnavailable, got %v", err)
			},
		},
	}
}

func TestImage_Create_ProcessorDownloadFailureWritesNothing(t *testing.T) {
	for _, tt := range processorDownloadFailureCases() {
		t.Run(tt.name, func(t *testing.T) {
			pending := imageTestPendingKey("jpg")
			media := &fakeMediaStorage{
				inspectSize: int64(len(fetchTestJPEG)),
				inspectHead: fetchTestJPEG,
				downloadErr: tt.downloadErr,
				uploadURL:   coverTestPublicBaseURL + "/images/x.webp",
			}
			repo := testsupport.NewStubRepo()
			processor := &fakeImageProcessor{output: coverTestWEBP}
			svc := webPTestService(repo, nil, media, nil, processor)

			input := validInput()
			input.Images = imageInputs(pending)

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			tt.check(t, err)
			assert.Equal(t, []string{pending}, media.downloadKeys)
			assert.Empty(t, media.uploadKeys, "nothing may be stored when the download fails")
			assert.Empty(t, media.copySrc)
			assert.Empty(t, processor.inputs, "nothing may be converted when the download fails")
			assert.Zero(t, repo.CreateCalls)
			assert.Empty(t, repo.Items)
		})
	}
}

func TestImage_Update_ProcessorDownloadFailureKeepsArticle(t *testing.T) {
	const slug = "webp-article"
	for _, tt := range processorDownloadFailureCases() {
		t.Run(tt.name, func(t *testing.T) {
			repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
			old := []string{coverTestPublicBaseURL + "/images/" + slug + "-aaaaaaaa.jpg"}
			seedImageArticle(repo.StubRepo, slug, old)
			id := seededID(repo.StubRepo, slug)
			pending := imageTestPendingKey("jpg")
			media := &fakeMediaStorage{
				inspectSize: int64(len(fetchTestJPEG)),
				inspectHead: fetchTestJPEG,
				downloadErr: tt.downloadErr,
				uploadURL:   coverTestPublicBaseURL + "/images/x.webp",
			}
			processor := &fakeImageProcessor{output: coverTestWEBP}
			svc := webPTestService(repo, nil, media, nil, processor)

			input := validInput()
			input.Images = imageInputs(pending)

			updated, err := svc.Update(context.Background(), slug, input)

			require.Error(t, err)
			assert.Nil(t, updated)
			tt.check(t, err)
			assert.Equal(t, []string{pending}, media.downloadKeys)
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, processor.inputs)
			assert.Zero(t, repo.updateCalls)
			assert.Equal(t, old, repo.Items[id].ImageURLs, "the stored images must stay untouched")
		})
	}
}

func TestVideo_Create_ProcessorNeverTouchesVideos(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	media := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: videoTestMP4Head(),
		copyURL:     coverTestPublicBaseURL + "/videos/final-abcdef12.mp4",
	}
	repo := testsupport.NewStubRepo()
	processor := &fakeImageProcessor{output: coverTestWEBP}
	svc := webPTestService(repo, nil, media, nil, processor)

	input := validInput()
	input.VideoKey = pending

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.NotNil(t, created.Video)
	assert.Equal(t, models.VideoKindFile, created.Video.Kind)
	assert.Equal(t, media.copyURL, created.Video.URL)
	require.Len(t, media.copySrc, 1, "videos must still be copied into place")
	assert.Equal(t, pending, media.copySrc[0])
	require.Len(t, media.copyDst, 1)
	assertVideoDstKey(t, media.copyDst[0], created.Slug, "mp4")
	assert.Empty(t, processor.inputs, "a video must never be sent to the image processor")
	assert.Empty(t, media.downloadKeys)
	assert.Empty(t, media.uploadKeys)
	assert.Contains(t, media.deleteKeys, pending, "the pending video must be released after the save")
}

func TestService_Create_ProcessorClassifiesErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		validation bool
	}{
		{name: "undecodable image", err: fmt.Errorf("decode: %w", imgconverter.ErrUnsupportedImage), validation: true},
		{name: "too many pixels", err: fmt.Errorf("check: %w", imgconverter.ErrImageTooLarge), validation: true},
		{name: "encoder failure", err: errors.New("encode webp: out of memory")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/x.webp"}
			processor := &fakeImageProcessor{err: tt.err}
			svc := webPTestService(repo, storage, nil, nil, processor)
			input := validInput()
			input.Cover = &CoverUpload{
				Body:        bytes.NewReader(fetchTestJPEG),
				Filename:    "x.jpg",
				ContentType: "image/jpeg",
				Size:        int64(len(fetchTestJPEG)),
			}

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			if tt.validation {
				requireValidationField(t, err, "cover")
				assert.False(t, errors.Is(err, errs.ErrServiceUnavailable))
			} else {
				_, isValidation := errors.AsType[*errs.ValidationError](err)
				assert.False(t, isValidation, "an encoder failure is not the client's fault: %v", err)
				assert.ErrorIs(t, err, errs.ErrServiceUnavailable)
			}
			assert.Empty(t, storage.uploadKeys)
			assert.Zero(t, repo.CreateCalls)
		})
	}
}

func TestImage_Create_RejectedPendingConversionDeletesUpload(t *testing.T) {
	tests := []struct {
		name          string
		err           error
		wantField     bool
		wantDeleteKey bool
	}{
		{name: "undecodable upload is dropped", err: fmt.Errorf("decode: %w", imgconverter.ErrUnsupportedImage),
			wantField: true, wantDeleteKey: true},
		{name: "encoder failure keeps the upload", err: errors.New("encode webp: out of memory")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pending := imageTestPendingKey("jpg")
			media := &fakeMediaStorage{
				inspectSize:  int64(len(fetchTestJPEG)),
				inspectHead:  fetchTestJPEG,
				downloadData: fetchTestJPEG,
				uploadURL:    coverTestPublicBaseURL + "/images/x.webp",
			}
			repo := testsupport.NewStubRepo()
			processor := &fakeImageProcessor{err: tt.err}
			svc := webPTestService(repo, nil, media, nil, processor)
			input := validInput()
			input.Images = imageInputs(pending)

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			if tt.wantField {
				requireValidationField(t, err, "images")
			} else {
				assert.ErrorIs(t, err, errs.ErrServiceUnavailable)
			}
			if tt.wantDeleteKey {
				assert.Equal(t, []string{pending}, media.deleteKeys, "a rejected pending upload must be deleted")
			} else {
				assert.Empty(t, media.deleteKeys, "an internal failure must keep the pending upload")
			}
			assert.Empty(t, media.uploadKeys)
			assert.Zero(t, repo.CreateCalls)
		})
	}
}

// --- Image archive: stored covers and photos, listed and copied into an article ---

const (
	archiveCoverURL = coverTestPublicBaseURL + "/covers/inshyi-abcdef12.jpg"
	archivePhotoURL = coverTestPublicBaseURL + "/images/inshyi-12345678.jpg"
)

// newArchiveTestService builds a service with cover and media storage and no fetcher, so an
// archive photo can only reach the article through storage.
func newArchiveTestService(
	repo NewsRepository,
	storage ImageStorage,
	media MediaStorage,
	processor ImageProcessor,
) *NewsService {
	return NewNewsService(repo, slog.New(&captureHandler{}), storage, media, coverTestPublicBaseURL, nil, nil, nil, processor)
}

// seedArchiveArticle stores an article with a cover and photos, created at the given time.
func seedArchiveArticle(
	repo *testsupport.StubRepo,
	slug string,
	createdAt time.Time,
	cover string,
	images ...ImageInput,
) *models.News {
	news := seedSlugArticle(repo, slug, "Новина "+slug)
	news.CreatedAt = createdAt
	news.CoverURL = cover
	news.CoverCaption = "Обкладинка " + slug
	news.CoverAuthor = "Фотограф " + slug
	news.ImageURLs, news.ImageCaptions, news.ImageAuthors = splitImages(images)

	return news
}

func TestArchive_ListShowsStoredCoversAndPhotosNewestFirst(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newArchiveTestService(repo, &fakeImageStorage{}, &fakeMediaStorage{}, nil)
	now := time.Now().UTC()
	seedArchiveArticle(repo, "stara", now.Add(-time.Hour), coverTestPublicBaseURL+"/covers/stara-11111111.webp")
	seedArchiveArticle(repo, "nova", now, coverTestPublicBaseURL+"/covers/nova-22222222.webp",
		ImageInput{URL: coverTestPublicBaseURL + "/images/nova-33333333.webp", Caption: "Кіт на даху", Author: "Олена"},
		ImageInput{URL: "https://elsewhere.example/photo.jpg", Caption: "Чуже фото"},
	)
	seedArchiveArticle(repo, "zovnishnia", now.Add(-2*time.Hour), "https://elsewhere.example/cover.jpg")

	result, err := svc.ListArchiveImages(context.Background(), 1, 10, "")

	require.NoError(t, err)
	assert.False(t, result.HasMore)
	assert.Equal(t, 1, result.Page)
	assert.Equal(t, 10, result.Limit)
	require.Len(t, result.Items, 3, "links outside the storage are not in the archive")
	assert.Equal(t, coverTestPublicBaseURL+"/covers/nova-22222222.webp", result.Items[0].URL)
	assert.Equal(t, models.ArchiveKindCover, result.Items[0].Kind)
	assert.Equal(t, "Обкладинка nova", result.Items[0].Caption)
	assert.Equal(t, "Фотограф nova", result.Items[0].Author)
	assert.Equal(t, "nova", result.Items[0].NewsSlug)
	assert.Equal(t, "Новина nova", result.Items[0].NewsTitle)
	assert.Equal(t, coverTestPublicBaseURL+"/images/nova-33333333.webp", result.Items[1].URL)
	assert.Equal(t, models.ArchiveKindImage, result.Items[1].Kind)
	assert.Equal(t, "Кіт на даху", result.Items[1].Caption)
	assert.Equal(t, "Олена", result.Items[1].Author)
	assert.Equal(t, "stara", result.Items[2].NewsSlug)
	assert.Equal(t, []string{coverTestPublicBaseURL + "/"}, repo.LastArchivePrefixes)
}

func TestArchive_ListPages(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newArchiveTestService(repo, &fakeImageStorage{}, &fakeMediaStorage{}, nil)
	now := time.Now().UTC()
	for i, slug := range []string{"persha", "druha", "tretia"} {
		seedArchiveArticle(repo, slug, now.Add(-time.Duration(i)*time.Hour), coverTestPublicBaseURL+"/covers/"+slug+"-abcdef12.webp")
	}

	first, err := svc.ListArchiveImages(context.Background(), 1, 2, "")
	require.NoError(t, err)
	second, err := svc.ListArchiveImages(context.Background(), 2, 2, "")
	require.NoError(t, err)

	assert.True(t, first.HasMore)
	require.Len(t, first.Items, 2)
	assert.Equal(t, "persha", first.Items[0].NewsSlug)
	assert.False(t, second.HasMore)
	require.Len(t, second.Items, 1)
	assert.Equal(t, "tretia", second.Items[0].NewsSlug)
}

func TestArchive_ListSearchesTitleCaptionAndAuthor(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newArchiveTestService(repo, &fakeImageStorage{}, &fakeMediaStorage{}, nil)
	now := time.Now().UTC()
	seedArchiveArticle(repo, "pro-kota", now, "",
		ImageInput{URL: coverTestPublicBaseURL + "/images/pro-kota-33333333.webp", Caption: "Кіт на даху", Author: "Олена"},
	)
	seedArchiveArticle(repo, "pro-psa", now, coverTestPublicBaseURL+"/covers/pro-psa-22222222.webp")

	tests := []struct {
		query string
		want  []string
	}{
		{query: "  кІТ ", want: []string{"pro-kota"}},
		{query: "олена", want: []string{"pro-kota"}},
		{query: "новина pro-psa", want: []string{"pro-psa"}},
		{query: "нічого", want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			result, err := svc.ListArchiveImages(context.Background(), 1, 10, tt.query)

			require.NoError(t, err)
			var slugs []string
			for _, item := range result.Items {
				slugs = append(slugs, item.NewsSlug)
			}
			assert.Equal(t, tt.want, slugs)
			assert.Equal(t, strings.TrimSpace(tt.query), repo.LastArchiveQuery, "the query reaches the repository trimmed")
		})
	}
}

func TestArchive_ListRejectsBadInput(t *testing.T) {
	svc := newArchiveTestService(testsupport.NewStubRepo(), &fakeImageStorage{}, &fakeMediaStorage{}, nil)
	ctx := context.Background()

	_, err := svc.ListArchiveImages(ctx, 1, 10, strings.Repeat("я", MaxArchiveQueryLen+1))
	requireValidationField(t, err, "q")

	_, err = svc.ListArchiveImages(ctx, 0, 10, "")
	assert.ErrorIs(t, err, errs.ErrInvalidInput)

	_, err = svc.ListArchiveImages(ctx, 1, 0, "")
	assert.ErrorIs(t, err, errs.ErrInvalidInput)

	result, err := svc.ListArchiveImages(ctx, 1, MaxPageLimit+50, "")
	require.NoError(t, err)
	assert.Equal(t, MaxPageLimit, result.Limit)
}

func TestArchive_ListIsEmptyWithoutStorage(t *testing.T) {
	repo := testsupport.NewStubRepo()
	seedArchiveArticle(repo, "nova", time.Now().UTC(), coverTestPublicBaseURL+"/covers/nova-22222222.webp")
	svc, _ := newTestService()
	svc.repo = repo

	result, err := svc.ListArchiveImages(context.Background(), 1, 10, "")

	require.NoError(t, err)
	assert.Empty(t, result.Items)
	assert.False(t, result.HasMore)
}

func TestArchive_ListReportsRepositoryFailure(t *testing.T) {
	repo := testsupport.NewStubRepo()
	repo.ListErr = errors.New("db down")
	svc := newArchiveTestService(repo, &fakeImageStorage{}, &fakeMediaStorage{}, nil)

	_, err := svc.ListArchiveImages(context.Background(), 1, 10, "")

	require.Error(t, err)
	assert.ErrorContains(t, err, "db down")
}

func TestArchive_CoverFromArchiveIsCopied(t *testing.T) {
	tests := []struct {
		name string
		url  string
		key  string
	}{
		{name: "another article's cover", url: archiveCoverURL, key: "covers/inshyi-abcdef12.jpg"},
		{name: "another article's photo", url: archivePhotoURL, key: "images/inshyi-12345678.jpg"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/copy.jpg"}
			media := &fakeMediaStorage{downloadData: fetchTestJPEG}
			svc := newArchiveTestService(repo, storage, media, nil)
			input := validInput()
			input.CoverURL = tt.url

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			assert.Equal(t, []string{tt.key}, media.downloadKeys, "the archive photo is read from storage")
			assert.Equal(t, []int64{MaxCoverBytes}, media.downloadMax)
			require.Len(t, storage.uploadKeys, 1, "the article gets its own copy")
			assertCoverKey(t, storage.uploadKeys[0], created.Slug, "jpg")
			assert.Equal(t, fetchTestJPEG, storage.uploadBody)
			assert.Equal(t, storage.uploadURL, created.CoverURL, "the article must not share the other article's object")
			assert.Equal(t, storage.uploadURL, repo.Items[created.ID].CoverURL)
		})
	}
}

func TestArchive_CoverCopyIsConverted(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/copy.webp"}
	media := &fakeMediaStorage{downloadData: fetchTestJPEG}
	processor := &fakeImageProcessor{output: coverTestWEBP}
	svc := newArchiveTestService(repo, storage, media, processor)
	input := validInput()
	input.CoverURL = archiveCoverURL

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, [][]byte{fetchTestJPEG}, processor.inputs)
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], created.Slug, "webp")
	assert.Equal(t, coverTestWEBP, storage.uploadBody)
}

func TestArchive_UpdateCopiesAnotherArticlesCoverAndKeepsItsOwn(t *testing.T) {
	const slug = "vlasna"
	ownURL := coverTestPublicBaseURL + "/covers/vlasna-11111111.jpg"

	t.Run("another article's cover", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedCoverArticle(repo, slug, ownURL)
		storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/vlasna-copy.jpg"}
		media := &fakeMediaStorage{downloadData: fetchTestJPEG}
		svc := newArchiveTestService(repo, storage, media, nil)
		input := validInput()
		input.CoverURL = archiveCoverURL

		updated, err := svc.Update(context.Background(), slug, input)

		require.NoError(t, err)
		assert.Equal(t, []string{"covers/inshyi-abcdef12.jpg"}, media.downloadKeys)
		assert.Equal(t, storage.uploadURL, updated.CoverURL)
		assert.Equal(t, []string{"covers/vlasna-11111111.jpg"}, storage.deleteKeys, "the replaced own cover is removed")
		assert.NotContains(t, storage.deleteKeys, "covers/inshyi-abcdef12.jpg", "the archive photo stays")
	})

	t.Run("own cover", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedCoverArticle(repo, slug, ownURL)
		storage := &fakeImageStorage{}
		media := &fakeMediaStorage{downloadData: fetchTestJPEG}
		svc := newArchiveTestService(repo, storage, media, nil)
		input := validInput()
		input.CoverURL = ownURL

		updated, err := svc.Update(context.Background(), slug, input)

		require.NoError(t, err)
		assert.Empty(t, media.downloadKeys, "the article's own cover is kept as is")
		assert.Empty(t, storage.uploadKeys)
		assert.Equal(t, ownURL, updated.CoverURL)
	})
}

func TestArchive_CoverDownloadFailure(t *testing.T) {
	tests := []struct {
		name  string
		err   error
		check func(t *testing.T, err error)
	}{
		{
			name: "photo no longer exists",
			err:  errs.ErrObjectNotFound,
			check: func(t *testing.T, err error) {
				requireValidationField(t, err, "cover_url")
			},
		},
		{
			name: "storage outage",
			err:  errors.New("r2 is down"),
			check: func(t *testing.T, err error) {
				assert.ErrorIs(t, err, errs.ErrServiceUnavailable)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/copy.jpg"}
			media := &fakeMediaStorage{downloadErr: tt.err}
			svc := newArchiveTestService(repo, storage, media, nil)
			input := validInput()
			input.CoverURL = archiveCoverURL

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			tt.check(t, err)
			assert.Empty(t, storage.uploadKeys)
			assert.Zero(t, repo.CreateCalls)
		})
	}
}

func TestArchive_PhotosFromArchiveAreCopied(t *testing.T) {
	repo := testsupport.NewStubRepo()
	media := &fakeMediaStorage{
		downloadData: fetchTestJPEG,
		uploadURL:    coverTestPublicBaseURL + "/images/copy.jpg",
	}
	svc := newArchiveTestService(repo, &fakeImageStorage{}, media, nil)
	input := validInput()
	input.Images = []ImageInput{
		{URL: archivePhotoURL, Caption: "Кіт на даху", Author: "Олена"},
		{URL: archiveCoverURL, Caption: "Обкладинка", Author: "Петро"},
	}

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, []string{"images/inshyi-12345678.jpg", "covers/inshyi-abcdef12.jpg"}, media.downloadKeys)
	require.Len(t, media.uploadKeys, 2, "each archive photo gets its own copy")
	for _, key := range media.uploadKeys {
		assertImageDstKey(t, key, created.Slug, "jpg")
	}
	assert.Empty(t, media.copySrc)
	assert.Empty(t, media.deleteKeys, "archive photos stay where they are")
	assert.Equal(t, []string{media.uploadURL, media.uploadURL}, created.ImageURLs)
	assert.Equal(t, []string{"Кіт на даху", "Обкладинка"}, created.ImageCaptions)
	assert.Equal(t, []string{"Олена", "Петро"}, created.ImageAuthors)
}

func TestArchive_UpdateCopiesPhotoOfSameSlugWithAnotherSuffix(t *testing.T) {
	const slug = "image-article"
	current := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
	other := coverTestPublicBaseURL + "/images/" + slug + "-00000000.jpg"
	repo := testsupport.NewStubRepo()
	seedImageArticle(repo, slug, []string{current})
	media := &fakeMediaStorage{downloadData: fetchTestJPEG, uploadURL: coverTestPublicBaseURL + "/images/copy.jpg"}
	svc := newArchiveTestService(repo, &fakeImageStorage{}, media, nil)
	input := validInput()
	input.Images = imageInputs(current, other)

	updated, err := svc.Update(context.Background(), slug, input)

	require.NoError(t, err)
	assert.Equal(t, []string{"images/" + slug + "-00000000.jpg"}, media.downloadKeys)
	assert.Equal(t, []string{current, media.uploadURL}, updated.ImageURLs)
	assert.Empty(t, media.deleteKeys)
}

func TestArchive_PhotoDownloadFailure(t *testing.T) {
	tests := []struct {
		name  string
		err   error
		check func(t *testing.T, err error)
	}{
		{
			name: "photo no longer exists",
			err:  errs.ErrObjectNotFound,
			check: func(t *testing.T, err error) {
				requireValidationField(t, err, "images")
			},
		},
		{
			name: "photo over the size cap",
			err:  errs.ErrPayloadTooLarge,
			check: func(t *testing.T, err error) {
				requireValidationField(t, err, "images")
			},
		},
		{
			name: "storage outage",
			err:  errors.New("r2 is down"),
			check: func(t *testing.T, err error) {
				assert.ErrorIs(t, err, errs.ErrServiceUnavailable)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			media := &fakeMediaStorage{downloadErr: tt.err, uploadURL: coverTestPublicBaseURL + "/images/copy.jpg"}
			svc := newArchiveTestService(repo, &fakeImageStorage{}, media, nil)
			input := validInput()
			input.Images = imageInputs(archivePhotoURL)

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			tt.check(t, err)
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, media.deleteKeys, "a failed copy must not touch the archive photo")
			assert.Zero(t, repo.CreateCalls)
		})
	}
}

// --- Image file names: the editor names the stored cover and photo files ---

// namedTestService builds a service with cover and media storage, a fetcher returning a JPEG and no
// processor, so stored files keep the .jpg extension of what came in.
func namedTestService(repo NewsRepository, storage *fakeImageStorage, media *fakeMediaStorage) *NewsService {
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}

	return NewNewsService(repo, slog.New(&captureHandler{}), storage, media, coverTestPublicBaseURL, fetcher, nil, nil, nil)
}

func TestFileName_CoverIsStoredUnderTheTypedName(t *testing.T) {
	tests := []struct {
		name  string
		typed string
		key   string
	}{
		{name: "cyrillic with spaces kept as typed", typed: "Кіт на даху", key: "covers/Кіт на даху.jpg"},
		{name: "surrounding spaces trimmed", typed: "  Кіт  ", key: "covers/Кіт.jpg"},
		{name: "typed extension dropped", typed: "kit.JPEG", key: "covers/kit.jpg"},
		{name: "another typed extension dropped", typed: "kit.webp", key: "covers/kit.jpg"},
		{name: "inner dots kept", typed: "v1.2 фінал", key: "covers/v1.2 фінал.jpg"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/named.jpg"}
			svc := namedTestService(repo, storage, &fakeMediaStorage{})
			input := validInput()
			input.CoverURL = "https://elsewhere.example/cat.jpg"
			input.CoverFileName = tt.typed

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			assert.Equal(t, []string{tt.key}, storage.uploadKeys)
			assert.Equal(t, storage.uploadURL, created.CoverURL)
		})
	}
}

func TestFileName_EmptyNameKeepsTheAutomaticCoverKey(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/auto.jpg"}
	svc := namedTestService(repo, storage, &fakeMediaStorage{})
	input := validInput()
	input.CoverURL = "https://elsewhere.example/cat.jpg"
	input.CoverFileName = "   "

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], created.Slug, "jpg")
}

func TestFileName_TakenCoverNameGetsANumber(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeImageStorage{
		uploadURL: coverTestPublicBaseURL + "/covers/named.jpg",
		taken:     map[string]bool{"covers/Кіт.jpg": true, "covers/Кіт-2.jpg": true},
	}
	svc := namedTestService(repo, storage, &fakeMediaStorage{})
	input := validInput()
	input.CoverURL = "https://elsewhere.example/cat.jpg"
	input.CoverFileName = "Кіт"

	_, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, []string{"covers/Кіт.jpg", "covers/Кіт-2.jpg", "covers/Кіт-3.jpg"}, storage.uploadKeys,
		"another article's file is never overwritten")
	assert.Empty(t, storage.deleteKeys)
}

func TestFileName_EveryNumberTakenIsAFieldError(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeImageStorage{uploadErr: fmt.Errorf("object exists: %w", errs.ErrConflict)}
	svc := namedTestService(repo, storage, &fakeMediaStorage{})
	input := validInput()
	input.CoverURL = "https://elsewhere.example/cat.jpg"
	input.CoverFileName = "Кіт"

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	requireValidationField(t, err, "cover_file_name")
	assert.NotErrorIs(t, err, errs.ErrConflict, "a taken file name must not read as a taken article link")
	assert.Len(t, storage.uploadKeys, MaxFileNameAttempts)
	assert.Empty(t, repo.Items, "the half-created article is removed")
}

func TestFileName_InvalidNamesAreRejectedBeforeStorage(t *testing.T) {
	tests := []struct {
		name  string
		typed string
	}{
		{name: "slash", typed: "a/b"},
		{name: "backslash", typed: `a\b`},
		{name: "question mark", typed: "a?b"},
		{name: "hash", typed: "a#b"},
		{name: "percent", typed: "50%"},
		{name: "quote", typed: `a"b`},
		{name: "angle brackets", typed: "a<b>"},
		{name: "pipe", typed: "a|b"},
		{name: "star", typed: "a*b"},
		{name: "control character", typed: "a\tb"},
		{name: "double dot", typed: "a..b"},
		{name: "leading dot", typed: ".hidden"},
		{name: "only an extension", typed: ".jpg"},
		{name: "too long", typed: strings.Repeat("я", MaxFileNameLen+1)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/x.jpg"}
			media := &fakeMediaStorage{uploadURL: coverTestPublicBaseURL + "/images/x.jpg"}
			svc := namedTestService(repo, storage, media)

			cover := validInput()
			cover.CoverURL = "https://elsewhere.example/cat.jpg"
			cover.CoverFileName = tt.typed
			_, err := svc.Create(context.Background(), cover)
			requireValidationField(t, err, "cover_file_name")

			photo := validInput()
			photo.Images = []ImageInput{{URL: "https://elsewhere.example/cat.jpg", FileName: tt.typed}}
			_, err = svc.Create(context.Background(), photo)
			requireValidationField(t, err, "images")

			assert.Empty(t, storage.uploadKeys)
			assert.Empty(t, media.uploadKeys)
			assert.Zero(t, repo.CreateCalls)
		})
	}
}

func TestFileName_LongestNameIsAccepted(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/x.jpg"}
	svc := namedTestService(repo, storage, &fakeMediaStorage{})
	input := validInput()
	input.CoverURL = "https://elsewhere.example/cat.jpg"
	input.CoverFileName = strings.Repeat("я", MaxFileNameLen)

	_, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, []string{"covers/" + strings.Repeat("я", MaxFileNameLen) + ".jpg"}, storage.uploadKeys)
}

func TestFileName_PhotosAreStoredUnderTheirNames(t *testing.T) {
	repo := testsupport.NewStubRepo()
	media := &fakeMediaStorage{
		uploadURL:    coverTestPublicBaseURL + "/images/named.jpg",
		inspectSize:  int64(len(fetchTestJPEG)),
		inspectHead:  fetchTestJPEG,
		downloadData: fetchTestJPEG,
	}
	svc := namedTestService(repo, &fakeImageStorage{}, media)
	input := validInput()
	input.Images = []ImageInput{
		{URL: imageTestPendingKey("jpg"), FileName: "Кіт на даху"},
		{URL: "https://elsewhere.example/cat.jpg", FileName: "Кіт на даху"},
		{URL: "https://elsewhere.example/dog.jpg"},
	}

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.Len(t, media.uploadKeys, 4)
	assert.Equal(t, "images/Кіт на даху.jpg", media.uploadKeys[0], "a named upload is stored from its bytes")
	assert.Equal(t, []string{"images/Кіт на даху.jpg", "images/Кіт на даху-2.jpg"}, media.uploadKeys[1:3],
		"the same name twice in one article is numbered")
	assertImageDstKey(t, media.uploadKeys[3], created.Slug, "jpg")
	assert.Empty(t, media.copySrc, "a named upload is never copied over an existing object")
	assert.Equal(t, []string{imageTestPendingKey("jpg")}, media.downloadKeys)
	assert.Contains(t, media.deleteKeys, imageTestPendingKey("jpg"), "the pending upload is released")
}

func TestFileName_PhotoNamesAreConverted(t *testing.T) {
	repo := testsupport.NewStubRepo()
	media := &fakeMediaStorage{
		uploadURL:    coverTestPublicBaseURL + "/images/named.webp",
		inspectSize:  int64(len(fetchTestJPEG)),
		inspectHead:  fetchTestJPEG,
		downloadData: fetchTestJPEG,
	}
	svc := webPTestService(repo, &fakeImageStorage{}, media, nil, &fakeImageProcessor{output: coverTestWEBP})
	input := validInput()
	input.Images = []ImageInput{{URL: imageTestPendingKey("jpg"), FileName: "Кіт.png"}}

	_, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, []string{"images/Кіт.webp"}, media.uploadKeys)
}

func TestFileName_RenamingAStoredPhotoMovesIt(t *testing.T) {
	const slug = "image-article"
	current := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
	other := coverTestPublicBaseURL + "/images/" + slug + "-12345678.jpg"
	repo := testsupport.NewStubRepo()
	seedImageArticle(repo, slug, []string{current, other})
	media := &fakeMediaStorage{downloadData: fetchTestJPEG, uploadURL: coverTestPublicBaseURL + "/images/renamed.jpg"}
	svc := namedTestService(repo, &fakeImageStorage{}, media)
	input := validInput()
	input.Images = []ImageInput{
		{URL: current, FileName: "Новий кадр", Caption: "Підпис"},
		{URL: other, FileName: slug + "-12345678"},
	}

	updated, err := svc.Update(context.Background(), slug, input)

	require.NoError(t, err)
	assert.Equal(t, []string{"images/" + slug + "-abcdef12.jpg"}, media.downloadKeys, "only the renamed photo is read")
	assert.Equal(t, []string{"images/Новий кадр.jpg"}, media.uploadKeys)
	assert.Equal(t, []string{media.uploadURL, other}, updated.ImageURLs)
	assert.Equal(t, []string{"Підпис", ""}, updated.ImageCaptions)
	assert.Equal(t, []string{"images/" + slug + "-abcdef12.jpg"}, media.deleteKeys, "the old file is removed after the save")
}

func TestFileName_StoredNamedPhotoIsRecognisedByItsEscapedURL(t *testing.T) {
	const slug = "image-article"
	named := coverTestPublicBaseURL + "/images/%D0%9A%D1%96%D1%82%20%D0%BD%D0%B0%20%D0%B4%D0%B0%D1%85%D1%83.jpg"

	t.Run("same name keeps the file", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedImageArticle(repo, slug, []string{named})
		media := &fakeMediaStorage{downloadData: fetchTestJPEG}
		svc := namedTestService(repo, &fakeImageStorage{}, media)
		input := validInput()
		input.Images = []ImageInput{{URL: named, FileName: "Кіт на даху"}}

		updated, err := svc.Update(context.Background(), slug, input)

		require.NoError(t, err)
		assert.Empty(t, media.downloadKeys)
		assert.Empty(t, media.uploadKeys)
		assert.Equal(t, []string{named}, updated.ImageURLs)
	})

	t.Run("a dropped photo is deleted by its key", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedImageArticle(repo, slug, []string{named})
		media := &fakeMediaStorage{}
		svc := namedTestService(repo, &fakeImageStorage{}, media)
		input := validInput()
		input.Images = []ImageInput{}

		_, err := svc.Update(context.Background(), slug, input)

		require.NoError(t, err)
		assert.Equal(t, []string{"images/Кіт на даху.jpg"}, media.deleteKeys)
	})

	t.Run("another article's named photo is copied from its key", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		media := &fakeMediaStorage{downloadData: fetchTestJPEG, uploadURL: coverTestPublicBaseURL + "/images/copy.jpg"}
		svc := namedTestService(repo, &fakeImageStorage{}, media)
		input := validInput()
		input.Images = []ImageInput{{URL: named}}

		_, err := svc.Create(context.Background(), input)

		require.NoError(t, err)
		assert.Equal(t, []string{"images/Кіт на даху.jpg"}, media.downloadKeys)
	})
}

func TestFileName_RenamingTheOwnCoverMovesIt(t *testing.T) {
	const slug = "vlasna"
	ownURL := coverTestPublicBaseURL + "/covers/vlasna-11111111.jpg"

	t.Run("new name", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedCoverArticle(repo, slug, ownURL)
		storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/renamed.jpg"}
		media := &fakeMediaStorage{downloadData: fetchTestJPEG}
		svc := namedTestService(repo, storage, media)
		input := validInput()
		input.CoverURL = ownURL
		input.CoverFileName = "Обкладинка"

		updated, err := svc.Update(context.Background(), slug, input)

		require.NoError(t, err)
		assert.Equal(t, []string{"covers/vlasna-11111111.jpg"}, media.downloadKeys)
		assert.Equal(t, []string{"covers/Обкладинка.jpg"}, storage.uploadKeys)
		assert.Equal(t, storage.uploadURL, updated.CoverURL)
		assert.Equal(t, []string{"covers/vlasna-11111111.jpg"}, storage.deleteKeys)
	})

	t.Run("same name", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedCoverArticle(repo, slug, ownURL)
		storage := &fakeImageStorage{}
		media := &fakeMediaStorage{downloadData: fetchTestJPEG}
		svc := namedTestService(repo, storage, media)
		input := validInput()
		input.CoverURL = ownURL
		input.CoverFileName = "vlasna-11111111"

		updated, err := svc.Update(context.Background(), slug, input)

		require.NoError(t, err)
		assert.Empty(t, media.downloadKeys)
		assert.Empty(t, storage.uploadKeys)
		assert.Equal(t, ownURL, updated.CoverURL)
	})

	t.Run("escaped own cover is replaced by its key", func(t *testing.T) {
		named := coverTestPublicBaseURL + "/covers/%D0%9A%D1%96%D1%82.jpg"
		repo := testsupport.NewStubRepo()
		seedCoverArticle(repo, slug, named)
		storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/new.jpg"}
		svc := namedTestService(repo, storage, &fakeMediaStorage{})
		input := validInput()
		input.CoverURL = "https://elsewhere.example/new.jpg"

		_, err := svc.Update(context.Background(), slug, input)

		require.NoError(t, err)
		assert.Equal(t, []string{"covers/Кіт.jpg"}, storage.deleteKeys)
	})
}

func TestFileName_ExternalCoverKeptAsIsIgnoresTheName(t *testing.T) {
	const slug = "zovnishnia"
	external := "https://elsewhere.example/cover.jpg"
	repo := testsupport.NewStubRepo()
	seedCoverArticle(repo, slug, external)
	storage := &fakeImageStorage{}
	media := &fakeMediaStorage{}
	svc := namedTestService(repo, storage, media)
	input := validInput()
	input.CoverURL = external
	input.CoverFileName = "Обкладинка"

	updated, err := svc.Update(context.Background(), slug, input)

	require.NoError(t, err)
	assert.Empty(t, storage.uploadKeys)
	assert.Empty(t, media.downloadKeys)
	assert.Equal(t, external, updated.CoverURL)
}

// --- Cover is cropped (ToWebP), article photos are fitted whole (FitToWebP) ---

func TestImage_Create_CoverIsCroppedAndGalleryPhotosAreFitted(t *testing.T) {
	fitted := append(append([]byte(nil), coverTestWEBP...), 'F')
	pending := imageTestPendingKey("jpg")
	linked := append([]byte(nil), fetchTestPNG...)

	tests := []struct {
		name    string
		image   string
		wantFit []byte
	}{
		{name: "pending upload", image: pending, wantFit: fetchTestJPEG},
		{name: "pasted link", image: "https://pics.example/shot", wantFit: linked},
		{name: "archive photo", image: archivePhotoURL, wantFit: fetchTestJPEG},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uploaded := append(append([]byte(nil), fetchTestJPEG...), 'C')
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/c.webp"}
			media := &fakeMediaStorage{
				inspectSize:  int64(len(fetchTestJPEG)),
				inspectHead:  fetchTestJPEG,
				downloadData: fetchTestJPEG,
				uploadURL:    coverTestPublicBaseURL + "/images/p.webp",
			}
			fetcher := &fakeFetcher{data: linked, mime: "image/png"}
			processor := &fakeImageProcessor{output: coverTestWEBP, fitOutput: fitted}
			svc := webPTestService(testsupport.NewStubRepo(), storage, media, fetcher, processor)
			input := validInput()
			input.Cover = &CoverUpload{
				Body:        bytes.NewReader(uploaded),
				Filename:    "cover.jpg",
				ContentType: "image/jpeg",
				Size:        int64(len(uploaded)),
			}
			input.Images = imageInputs(tt.image)

			_, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			assert.Equal(t, [][]byte{uploaded}, processor.coverInputs, "only the cover is cropped")
			assert.Equal(t, [][]byte{tt.wantFit}, processor.fitInputs, "the article photo is fitted, not cropped")
			assert.Equal(t, coverTestWEBP, storage.uploadBody)
			assert.Equal(t, fitted, media.uploadBody)
		})
	}
}
