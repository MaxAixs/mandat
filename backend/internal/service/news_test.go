package service

import (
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
	return newsServiceOver(repo, logger, nil, nil, "", nil, nil, nil, nil), repo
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
	return newsServiceOver(repo, slog.New(handler), storage, nil, coverTestPublicBaseURL, nil, nil, nil, nil)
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
		Media:     models.Media{Cover: models.Photo{URL: imageURL}},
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
	return newsServiceOver(repo, slog.New(handler), nil, nil, "", nil, nil, nil, nil)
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
	return newsServiceOver(repo, slog.New(&captureHandler{}), storage, media, coverTestPublicBaseURL, fetcher, nil, nil, nil)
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
		Media:     models.Media{Images: testsupport.Photos(images, nil, nil)},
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

	return newsServiceOver(repo, slog.New(handler), storage, nil, coverTestPublicBaseURL, fetcher, nil, nil, nil)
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
	return newsServiceOver(repo, slog.New(&captureHandler{}), storage, media, coverTestPublicBaseURL, fetcher, nil, nil, processor)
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
	return newsServiceOver(repo, slog.New(&captureHandler{}), nil, media, coverTestPublicBaseURL, nil, nil, nil, nil)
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
		Media:     models.Media{Video: video},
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

	return newsServiceOver(repo, logger, nil, nil, "", nil, nil, nil, nil), repo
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
	return newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, "", nil, store, notifier, nil)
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

	return newsServiceOver(repo, slog.New(handler), nil, nil, "", nil, nil, nil, nil), repo, handler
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

func (r *searchFakeRepo) DeleteArchiveImage(context.Context, string) error { return nil }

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

	return newsServiceOver(repo, logger, nil, nil, "", nil, nil, nil, nil)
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
	assert.Equal(t, "https://example.com/cover.jpg", updated.Media.Cover.URL)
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
	svc := newsServiceOver(repo, slog.New(handler), nil, nil, "", nil, nil, nil, nil)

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
			svc := newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)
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
	svc := newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)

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
	svc := newsServiceOver(repo, slog.New(handler), nil, nil, "", nil, nil, nil, nil)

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
	svc := newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)

	got, err := svc.GetHero(context.Background(), "")

	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, want.Slug, got.Slug)
	assert.True(t, repo.heroCalled, "GetHero must reach the repository")
}

func TestGetHero_ReturnsNilWhenNone(t *testing.T) {
	repo := &homeFeedStub{StubRepo: testsupport.NewStubRepo(), heroErr: errs.ErrNewsNotFound}
	handler := &captureHandler{}
	svc := newsServiceOver(repo, slog.New(handler), nil, nil, "", nil, nil, nil, nil)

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
	svc := newsServiceOver(repo, slog.New(handler), nil, nil, "", nil, nil, nil, nil)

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
		{"long author", func(in *NewsInput) { in.Author = strings.Repeat("Ж", 101) }, "author"},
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
	assert.Equal(t, "Підпис обкладинки", created.Media.Cover.Caption)
	assert.Equal(t, "Автор обкладинки", created.Media.Cover.Author)

	stored, ok := repo.Items[created.ID]
	require.True(t, ok)
	assert.Equal(t, created.MetaDescription, stored.MetaDescription)
	assert.Equal(t, created.Tags, stored.Tags)
	assert.Equal(t, created.Media.Cover.Caption, stored.Media.Cover.Caption)
	assert.Equal(t, created.Media.Cover.Author, stored.Media.Cover.Author)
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
	assert.Equal(t, "Новий підпис", updated.Media.Cover.Caption)
	assert.Equal(t, "Новий автор", updated.Media.Cover.Author)

	stored := repo.Items[created.ID]
	assert.Equal(t, updated.MetaDescription, stored.MetaDescription)
	assert.Equal(t, updated.Tags, stored.Tags)
	assert.Equal(t, updated.Media.Cover.Caption, stored.Media.Cover.Caption)
	assert.Equal(t, updated.Media.Cover.Author, stored.Media.Cover.Author)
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
	require.Len(t, testsupport.PhotoURLs(created.Media.Images), 2)
	assert.Equal(t, []string{media.copyURL, media.uploadURL}, testsupport.PhotoURLs(created.Media.Images))
	assert.Equal(t, []string{"Перше зображення", "Друге зображення"}, testsupport.PhotoCaptions(created.Media.Images),
		"captions must follow the stored image URLs in order")
	assert.Equal(t, []string{"Автор першого", "Автор другого"}, testsupport.PhotoAuthors(created.Media.Images),
		"authors must follow the stored image URLs in order")

	stored := repo.Items[created.ID]
	assert.Equal(t, testsupport.PhotoURLs(created.Media.Images), testsupport.PhotoURLs(stored.Media.Images))
	assert.Equal(t, testsupport.PhotoCaptions(created.Media.Images), testsupport.PhotoCaptions(stored.Media.Images))
	assert.Equal(t, testsupport.PhotoAuthors(created.Media.Images), testsupport.PhotoAuthors(stored.Media.Images))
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
	assert.Equal(t, []string{old[1], old[0]}, testsupport.PhotoURLs(updated.Media.Images))
	assert.Equal(t, []string{"Друге", "Перше"}, testsupport.PhotoCaptions(updated.Media.Images))
	assert.Equal(t, []string{"Автор другого", "Автор першого"}, testsupport.PhotoAuthors(updated.Media.Images))

	stored := repo.Items[seededID(repo, "article")]
	assert.Equal(t, testsupport.PhotoCaptions(updated.Media.Images), testsupport.PhotoCaptions(stored.Media.Images))
	assert.Equal(t, testsupport.PhotoAuthors(updated.Media.Images), testsupport.PhotoAuthors(stored.Media.Images))
}

func TestUpdate_NilImagesKeepsCurrentCaptionsAndAuthors(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc, repo := newTestService()
	old := []string{"https://pics.example/one.jpg", "https://pics.example/two.jpg"}
	seedImageArticle(repo, "article", old)
	seeded := repo.Items[seededID(repo, "article")]
	seeded.Media.Images = testsupport.Photos(old, []string{"Перше", "Друге"}, []string{"Автор першого", "Автор другого"})

	updated, err := svc.Update(context.Background(), "article", validInput())

	require.NoError(t, err)
	assert.Equal(t, old, testsupport.PhotoURLs(updated.Media.Images))
	assert.Equal(t, []string{"Перше", "Друге"}, testsupport.PhotoCaptions(updated.Media.Images),
		"an omitted Images key must keep the existing captions")
	assert.Equal(t, []string{"Автор першого", "Автор другого"}, testsupport.PhotoAuthors(updated.Media.Images),
		"an omitted Images key must keep the existing authors")

	stored := repo.Items[seeded.ID]
	assert.Equal(t, old, testsupport.PhotoURLs(stored.Media.Images))
	assert.Equal(t, []string{"Перше", "Друге"}, testsupport.PhotoCaptions(stored.Media.Images))
	assert.Equal(t, []string{"Автор першого", "Автор другого"}, testsupport.PhotoAuthors(stored.Media.Images))
}

func TestSaveTranslation_NormalizesNewFields(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewStubRepo()
	article := seedTranslatedArticle(repo, "article", string(models.LangUA))
	article.Media.Images = testsupport.Photos([]string{"https://pics.example/one.jpg", "https://pics.example/two.jpg"}, nil, nil)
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
			article.Media.Images = testsupport.Photos([]string{"https://pics.example/one.jpg", "https://pics.example/two.jpg"}, nil, nil)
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
			svc := newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)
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
			svc := newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)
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
	svc := newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)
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
	svc := newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)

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

// --- Rich text and the video caption ---

// --- Article text: sanitizing and visible-text validation ---

const richTextDirty = `<h2>Розділ</h2>` +
	`<p onclick="x()" class="c"><strong>Жирний</strong> <em>курсив</em> ` +
	`<a href="https://example.com" style="color:red">лінк</a> <q>«цитата»</q></p>` +
	`<script>alert(1)</script><p><a href="javascript:alert(1)">небезпечний</a></p><h3>Підрозділ</h3>`

const richTextClean = `<h2>Розділ</h2>` +
	`<p><strong>Жирний</strong> <em>курсив</em> ` +
	`<a href="https://example.com" target="_blank" rel="noopener noreferrer">лінк</a> <q>«цитата»</q></p>` +
	`<p>небезпечний</p><h3>Підрозділ</h3>`

func TestCreate_SanitizesRichTextAndMarksItHTML(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{"rich markup", richTextDirty, richTextClean},
		{"plain input becomes paragraphs", "Перший\n\nДругий\nТретій", "<p>Перший</p><p>Другий<br>Третій</p>"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo := newTestService()
			input := validInput()
			input.Text = tt.text

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			assert.Equal(t, tt.want, created.Text)
			assert.Equal(t, tt.want, repo.Items[created.ID].Text)
			assert.Equal(t, models.TextFormatHTML, repo.Items[created.ID].TextFormat)
		})
	}
}

func TestUpdate_SanitizesRichTextAndMarksItHTML(t *testing.T) {
	svc, repo := newTestService()
	seeded := seedSlugArticle(repo, "article", "Стаття")
	input := validInput()
	input.Text = richTextDirty

	_, err := svc.Update(context.Background(), seeded.Slug, input)

	require.NoError(t, err)
	assert.Equal(t, richTextClean, repo.Items[seeded.ID].Text)
	assert.Equal(t, models.TextFormatHTML, repo.Items[seeded.ID].TextFormat)
}

func TestCreate_EmptyMarkupIsNotText(t *testing.T) {
	future := time.Now().Add(time.Hour)
	empty := map[string]string{
		"empty paragraph":   "<p></p>",
		"paragraph with br": "<p><br></p>",
		"nbsp entity":       "&nbsp;",
		"nbsp paragraph":    "<p>&nbsp;</p>",
		"only script":       "<script>alert(1)</script>",
		"only telegram":     telegramMarked,
	}

	for name, text := range empty {
		t.Run(name, func(t *testing.T) {
			t.Run("published is rejected", func(t *testing.T) {
				svc, repo := newTestService()
				input := validInput()
				input.Status = models.StatusPublished
				input.Text = text

				_, err := svc.Create(context.Background(), input)

				requireValidationField(t, err, "text")
				assert.Empty(t, repo.Items)
			})
			t.Run("scheduled is rejected", func(t *testing.T) {
				svc, repo := newTestService()
				input := validInput()
				input.PublishAt = &future
				input.Text = text

				_, err := svc.Create(context.Background(), input)

				requireValidationField(t, err, "text")
				assert.Empty(t, repo.Items)
			})
			t.Run("draft is saved", func(t *testing.T) {
				svc, _ := newTestService()
				input := validInput()
				input.Text = text

				created, err := svc.Create(context.Background(), input)

				require.NoError(t, err)
				assert.NotContains(t, created.Text, "<script")
			})
		})
	}
}

func TestCreate_PublishesTextWithATelegramPost(t *testing.T) {
	svc, repo := newTestService()
	input := validInput()
	input.Status = models.StatusPublished
	input.Text = "<p>Перший</p>" + telegramMarked + "<p>Другий</p>"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, input.Text, repo.Items[created.ID].Text)
}

// --- Video caption lifecycle ---

const (
	captionEmbedURL = "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ"
	captionFileURL  = coverTestPublicBaseURL + "/videos/article-abcdef12.mp4"
)

func TestCreate_VideoCaption(t *testing.T) {
	tests := []struct {
		name    string
		caption string
		want    string
	}{
		{"trimmed", "  Підпис до відео  ", "Підпис до відео"},
		{"markup is removed", "<b>Підпис</b>", "Підпис"},
		{"exactly 300 Cyrillic runes", strings.Repeat("ж", MaxCaptionLen), strings.Repeat("ж", MaxCaptionLen)},
		{"optional", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, &fakeMediaStorage{})
			input := validInput()
			input.VideoURL = "https://youtu.be/dQw4w9WgXcQ"
			input.VideoCaption = tt.caption

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			assert.Equal(t, tt.want, repo.Items[created.ID].Media.Video.Caption)
		})
	}
}

func TestCreate_RejectsLongVideoCaption(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeMediaStorage{inspectSize: 100, inspectHead: videoTestMP4Head()}
	svc := newVideoTestService(repo, storage)
	input := validInput()
	input.VideoKey = videoTestPendingKey("mp4")
	input.VideoCaption = strings.Repeat("ж", MaxCaptionLen+1)

	_, err := svc.Create(context.Background(), input)

	requireValidationField(t, err, "video_caption")
	assert.Empty(t, repo.Items)
	assert.Empty(t, storage.copySrc, "an invalid article must not copy the upload")
}

func TestCreate_KeepsVideoCaptionForUploadedVideo(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeMediaStorage{inspectSize: 100, inspectHead: videoTestMP4Head(), copyURL: captionFileURL}
	svc := newVideoTestService(repo, storage)
	input := validInput()
	input.VideoKey = videoTestPendingKey("mp4")
	input.VideoCaption = "Підпис файлу"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, "Підпис файлу", created.Media.Video.Caption)
	assert.Equal(t, "Підпис файлу", repo.Items[created.ID].Media.Video.Caption)
}

func TestUpdate_VideoCaptionOfAReplacedVideo(t *testing.T) {
	tests := []struct {
		name      string
		updateErr error
	}{
		{name: "saved"},
		{name: "failed save keeps the old video", updateErr: errors.New("database is down")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			old := models.Video{Kind: models.VideoKindEmbed, URL: captionEmbedURL, Caption: "Старий підпис"}
			current := old
			seeded := seedVideoArticle(repo, "article", &current)
			repo.UpdateErr = tt.updateErr
			storage := &fakeMediaStorage{inspectSize: 100, inspectHead: videoTestMP4Head(), copyURL: captionFileURL}
			input := validInput()
			input.VideoKey = videoTestPendingKey("mp4")
			input.VideoCaption = "Новий підпис"

			updated, err := newVideoTestService(repo, storage).Update(context.Background(), "article", input)

			want := &old
			if tt.updateErr == nil {
				require.NoError(t, err)
				want = &models.Video{Kind: models.VideoKindFile, URL: captionFileURL, Caption: "Новий підпис"}
				assert.Equal(t, want, updated.Media.Video)
			} else {
				require.ErrorIs(t, err, tt.updateErr)
			}
			assert.Equal(t, want, repo.Items[seeded.ID].Media.Video)
		})
	}
}

func TestCreate_ClearsVideoCaptionWithoutVideo(t *testing.T) {
	svc, repo := newTestService()
	input := validInput()
	input.VideoCaption = "Підпис без відео"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Nil(t, created.Media.Video)
	assert.Nil(t, repo.Items[created.ID].Media.Video)
}

func TestUpdate_VideoCaptionFollowsTheVideo(t *testing.T) {
	tests := []struct {
		name     string
		video    models.Video
		videoURL string
		want     string
	}{
		{"kept embed", models.Video{Kind: models.VideoKindEmbed, URL: captionEmbedURL}, captionEmbedURL, "Новий підпис"},
		{"kept file", models.Video{Kind: models.VideoKindFile, URL: captionFileURL}, captionFileURL, "Новий підпис"},
		{"removed embed", models.Video{Kind: models.VideoKindEmbed, URL: captionEmbedURL}, "", ""},
		{"removed file", models.Video{Kind: models.VideoKindFile, URL: captionFileURL}, "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			video := tt.video
			seeded := seedVideoArticle(repo, "article", &video)
			seeded.Media.Video.Caption = "Старий підпис"
			svc := newVideoTestService(repo, &fakeMediaStorage{})
			input := validInput()
			input.VideoURL = tt.videoURL
			input.VideoCaption = "Новий підпис"

			updated, err := svc.Update(context.Background(), "article", input)

			require.NoError(t, err)
			if tt.videoURL == "" {
				assert.Nil(t, updated.Media.Video)
				assert.Nil(t, repo.Items[seeded.ID].Media.Video)

				return
			}
			assert.Equal(t, tt.want, updated.Media.Video.Caption)
			assert.Equal(t, tt.want, repo.Items[seeded.ID].Media.Video.Caption)
		})
	}
}

// --- Hand-edited translations ---

func TestValidateTranslation_SanitizesTextAndHandlesVideoCaption(t *testing.T) {
	tests := []struct {
		name      string
		hasVideo  bool
		caption   string
		want      string
		wantField string
	}{
		{"trimmed with video", true, "  Подпись  ", "Подпись", ""},
		{"markup is removed", true, "<em>Подпись</em>", "Подпись", ""},
		{"exactly 300 runes", true, strings.Repeat("ж", MaxCaptionLen), strings.Repeat("ж", MaxCaptionLen), ""},
		{"too long", true, strings.Repeat("ж", MaxCaptionLen+1), "", "video_caption"},
		{"forced empty without video", false, "Подпись", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text := models.TranslationText{Title: "Заголовок", Text: richTextDirty, VideoCaption: tt.caption}

			err := validateTranslation(&text, 0, tt.hasVideo)

			if tt.wantField != "" {
				requireValidationField(t, err, tt.wantField)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, richTextClean, text.Text)
			assert.Equal(t, tt.want, text.VideoCaption)
		})
	}
}

func TestSaveTranslation_StoresSanitizedTextAndVideoCaption(t *testing.T) {
	tests := []struct {
		name  string
		video *models.Video
		want  string
	}{
		{"embed video", &models.Video{Kind: models.VideoKindEmbed, URL: captionEmbedURL}, "Подпись"},
		{"uploaded video", &models.Video{Kind: models.VideoKindFile, URL: captionFileURL}, "Подпись"},
		{"no video", nil, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			article := seedTranslatedArticle(repo, "article", string(models.LangUA))
			article.Media.Video = tt.video
			store := newFakeNewsTranslationStore()
			svc := newsTranslationService(repo, store, nil)

			got, err := svc.SaveTranslation(context.Background(), "article", "ru", models.TranslationText{
				Title:        "Заголовок",
				Text:         richTextDirty,
				VideoCaption: "  Подпись  ",
			})

			require.NoError(t, err)
			require.Len(t, store.saves, 1)
			assert.Equal(t, richTextClean, store.saves[0].text.Text)
			assert.Equal(t, tt.want, store.saves[0].text.VideoCaption)
			require.Contains(t, got.Translations, models.LangRU)
			assert.Equal(t, tt.want, got.Translations[models.LangRU].VideoCaption)
		})
	}
}

const telegramMarked = `<figure data-telegram="mandat_ua/1969"></figure>`

// markedText has both kinds of markers; a translation keeps neither.
const markedText = `<figure data-photo="1"></figure><p>Перший</p>` +
	`<figure data-photo="2"></figure>` + telegramMarked + `<p>Другий</p>`

const unmarkedText = `<p>Перший</p><p>Другий</p>`

func TestValidateTranslation_StripsPhotoMarkers(t *testing.T) {
	text := models.TranslationText{Title: "Заголовок", Text: markedText}

	require.NoError(t, validateTranslation(&text, 0, false))

	assert.Equal(t, unmarkedText, text.Text)
}

func TestSaveTranslation_StoresNoPhotoMarkers(t *testing.T) {
	repo := testsupport.NewStubRepo()
	seedTranslatedArticle(repo, "article", string(models.LangUA))
	store := newFakeNewsTranslationStore()
	svc := newsTranslationService(repo, store, nil)

	_, err := svc.SaveTranslation(context.Background(), "article", "ru", models.TranslationText{
		Title: "Заголовок", Text: markedText,
	})

	require.NoError(t, err)
	require.Len(t, store.saves, 1)
	assert.Equal(t, unmarkedText, store.saves[0].text.Text)
}

// --- Browser tab title ---

func TestTabTitleValidationLimits(t *testing.T) {
	assert.Equal(t, 120, MaxTabTitleLen)
}

func TestValidateNews_TabTitleTrimsAndEnforcesLimit(t *testing.T) {
	tests := []struct {
		name      string
		tabTitle  string
		wantTitle string
		wantField string
	}{
		{"empty", "", "", ""},
		{"blank", "   ", "", ""},
		{"trimmed", "  Свій заголовок вкладки  ", "Свій заголовок вкладки", ""},
		{"exactly 120 runes", strings.Repeat("ж", 120), strings.Repeat("ж", 120), ""},
		{"121 runes rejected", strings.Repeat("ж", 121), "", "tab_title"},
		{"121 single-byte runes rejected", strings.Repeat("a", 121), "", "tab_title"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := validSeoInput()
			input.TabTitle = tt.tabTitle

			err := validateNews(&input)

			if tt.wantField != "" {
				requireValidationField(t, err, tt.wantField)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantTitle, input.TabTitle)
		})
	}
}

func TestNewsService_CreateAndUpdatePersistTabTitle(t *testing.T) {
	ctx := context.Background()
	repo := testsupport.NewStubRepo()
	svc := newsTranslationService(repo, nil, nil)

	input := validInput()
	input.TabTitle = "  Вкладка новини  "
	created, err := svc.Create(ctx, input)

	require.NoError(t, err)
	assert.Equal(t, "Вкладка новини", created.TabTitle)
	stored := repo.Items[created.ID]
	require.NotNil(t, stored)
	assert.Equal(t, "Вкладка новини", stored.TabTitle)

	update := validInput()
	update.TabTitle = "  Оновлена вкладка  "
	updated, err := svc.Update(ctx, created.Slug, update)

	require.NoError(t, err)
	assert.Equal(t, "Оновлена вкладка", updated.TabTitle)
	assert.Equal(t, "Оновлена вкладка", repo.Items[created.ID].TabTitle)
}

func TestSaveTranslation_NormalizesAndValidatesTabTitle(t *testing.T) {
	t.Run("trims and stores", func(t *testing.T) {
		ctx := context.Background()
		repo := testsupport.NewStubRepo()
		seedTranslatedArticle(repo, "article", string(models.LangUA))
		store := newFakeNewsTranslationStore()
		svc := newsTranslationService(repo, store, nil)

		got, err := svc.SaveTranslation(ctx, "article", "ru", models.TranslationText{
			Title:    "Заголовок",
			TabTitle: "  Вкладка перекладу  ",
		})

		require.NoError(t, err)
		require.Len(t, store.saves, 1)
		assert.Equal(t, "Вкладка перекладу", store.saves[0].text.TabTitle)
		require.Contains(t, got.Translations, models.LangRU)
		assert.Equal(t, "Вкладка перекладу", got.Translations[models.LangRU].TabTitle)
	})

	t.Run("rejects more than 120 runes", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedTranslatedArticle(repo, "article", string(models.LangUA))
		store := newFakeNewsTranslationStore()
		svc := newsTranslationService(repo, store, nil)

		_, err := svc.SaveTranslation(context.Background(), "article", "ru", models.TranslationText{
			Title:    "Заголовок",
			TabTitle: strings.Repeat("ж", 121),
		})

		requireValidationField(t, err, "tab_title")
		assert.Empty(t, store.saves, "an invalid translation must not reach the store")
	})
}

// --- Sitemap ---

// sitemapFakeRepo overrides only the sitemap read; other repository methods are unused here.
type sitemapFakeRepo struct {
	NewsRepository
	entries []models.SitemapArticle
	err     error
}

func (r *sitemapFakeRepo) ListPublishedSitemap(_ context.Context) ([]models.SitemapArticle, error) {
	if r.err != nil {
		return nil, r.err
	}

	return r.entries, nil
}

func newSitemapTestService(repo NewsRepository) *NewsService {
	return NewNewsService(repo, slog.New(&captureHandler{}), nil, nil, nil)
}

func TestNewsService_ListPublishedSitemapReturnsSlugsAndLanguages(t *testing.T) {
	want := []models.SitemapArticle{
		{Slug: "kyiv-news", Langs: []models.Lang{models.LangUA, models.LangRU}},
		{Slug: "english-story", Langs: []models.Lang{models.LangEN}},
	}
	svc := newSitemapTestService(&sitemapFakeRepo{entries: want})

	got, err := svc.ListPublishedSitemap(context.Background())

	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestNewsService_ListPublishedSitemapEmpty(t *testing.T) {
	svc := newSitemapTestService(&sitemapFakeRepo{})

	got, err := svc.ListPublishedSitemap(context.Background())

	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestNewsService_ListPublishedSitemapPropagatesRepositoryError(t *testing.T) {
	wantErr := errors.New("db down")
	svc := newSitemapTestService(&sitemapFakeRepo{err: wantErr})

	got, err := svc.ListPublishedSitemap(context.Background())

	require.ErrorIs(t, err, wantErr)
	assert.Empty(t, got)
}

// --- Article author ---

func TestValidateNews_Author(t *testing.T) {
	longest := strings.Repeat("Ж", 100)
	tests := []struct {
		name      string
		author    string
		source    string
		want      string
		wantField string
	}{
		{"empty without a source", "", "", "", ""},
		{"empty with a source", "", "Reuters", "", ""},
		{"trimmed without a source", "  Олена Петренко  ", "", "Олена Петренко", ""},
		{"set with a source", "Олена Петренко", "Reuters", "Олена Петренко", ""},
		{"100 Cyrillic characters after trimming", "  " + longest + "  ", "", longest, ""},
		{"101 Cyrillic characters", longest + "Ж", "", "", "author"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := validSeoInput()
			input.Author = tt.author
			input.Source = tt.source

			err := validateNews(&input)

			if tt.wantField == "" {
				require.NoError(t, err)
				assert.Equal(t, tt.want, input.Author)

				return
			}
			require.Error(t, err)
			assert.Equal(t, tt.wantField, seoValidationField(t, err))
		})
	}
}

func TestCreateAndUpdate_StoreTrimmedAuthor(t *testing.T) {
	ctx := context.Background()
	svc, repo := newTestService()
	input := validInput()
	input.Author = "  Олена Петренко  "

	created, err := svc.Create(ctx, input)
	require.NoError(t, err)
	assert.Equal(t, "Олена Петренко", created.Author)

	for _, step := range []struct{ author, want string }{{"  Іван Франко  ", "Іван Франко"}, {"", ""}} {
		input.Author = step.author
		updated, err := svc.Update(ctx, created.Slug, input)
		require.NoError(t, err)
		assert.Equal(t, step.want, updated.Author)

		stored, err := repo.GetBySlug(ctx, created.Slug)
		require.NoError(t, err)
		assert.Equal(t, step.want, stored.Author)
	}
}
