// Package service contains the business logic of the news platform.
package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/image/imgconverter"
	"github.com/maxaixs/mandat/backend/internal/models"
)

// slugTakenReason rejects a link another article uses now or used before.
const slugTakenReason = "another article already uses this link"

// Pagination limits for news lists.
const (
	DefaultPageLimit = 20
	MaxPageLimit     = 100
)

// Image archive limits: photos per page by default and the search query length.
const (
	DefaultArchiveLimit = 24
	MaxArchiveQueryLen  = 100
)

// Limits for published-news title search.
const (
	DefaultSearchLimit = 7
	MaxSearchLimit     = 20
	MaxSearchQueryLen  = 40
)

// MaxCoverBytes caps one cover image, uploaded or fetched from a pasted URL.
const MaxCoverBytes = 10 << 20

// Cover object keys: covers/<slug>-<random hex>.<ext>. The random part makes every
// upload a new object, so replacing a cover never overwrites the live one.
const (
	coverKeyPrefix      = "covers/"
	coverKeySuffixBytes = 4
)

// Stored file names the editor types: at most MaxFileNameLen characters; a taken name is
// numbered <name>-2 … <name>-MaxFileNameAttempts.
const (
	MaxFileNameLen      = 100
	MaxFileNameAttempts = 100
)

// pendingKeyPrefix holds direct uploads until an article claims them; an R2
// lifecycle rule deletes whatever is left there after a day.
const pendingKeyPrefix = "pending/"

// NewsRepository is the persistence contract the service depends on.
type NewsRepository interface {
	Create(ctx context.Context, news *models.News) error
	GetBySlug(ctx context.Context, slug string) (*models.News, error)
	GetLocalizedBySlug(ctx context.Context, slug string, lang models.Lang) (*models.News, error)
	List(ctx context.Context, filter models.ListFilter) ([]*models.News, error)
	ListPublished(ctx context.Context, filter models.ListFilter) ([]*models.News, error)
	ListPublishedSitemap(ctx context.Context) ([]models.SitemapArticle, error)
	ListHomeFeed(ctx context.Context, filter models.ListFilter) ([]*models.News, error)
	GetHero(ctx context.Context, lang models.Lang) (*models.News, error)
	SearchPublished(ctx context.Context, query string, lang models.Lang, limit int) ([]*models.News, error)
	FindSEODuplicates(ctx context.Context, excludeID uuid.UUID, title string, metaDescription string) (models.SEODuplicates, error)
	// SlugTaken reports a slug that an article other than excludeID uses now or used before.
	SlugTaken(ctx context.Context, slug string, excludeID uuid.UUID) (bool, error)
	// ListArchiveImages lists stored covers, photos and archive uploads whose URL starts with one of
	// urlPrefixes and whose article title, caption or author contains query: newest first.
	ListArchiveImages(
		ctx context.Context,
		urlPrefixes []string,
		query string,
		limit int,
		offset int,
	) ([]*models.ArchiveImage, error)
	// AddArchiveImage saves a photo added to the archive itself and fills its NewsCreatedAt.
	AddArchiveImage(ctx context.Context, image *models.ArchiveImage) error
	Update(ctx context.Context, news *models.News) error
	Delete(ctx context.Context, id uuid.UUID) error
}

// ImageStorage uploads and deletes cover images.
// The service owns this contract; internal/storage/r2 implements it.
type ImageStorage interface {
	Upload(ctx context.Context, key string, body io.Reader, contentType string) (string, error)
	Delete(ctx context.Context, key string) error
}

// MediaStorage presigns direct uploads and manages stored article videos and images;
// every video and image object is created and deleted through it.
// The service owns this contract; internal/storage/r2 implements it.
type MediaStorage interface {
	PresignPut(ctx context.Context, key string, contentType string, size int64, ttl time.Duration) (string, error)
	Upload(ctx context.Context, key string, body io.Reader, contentType string) (string, error)
	Inspect(ctx context.Context, key string, n int) (int64, []byte, error)
	Copy(ctx context.Context, srcKey string, dstKey string) (string, error)
	Download(ctx context.Context, key string, maxBytes int64) ([]byte, error)
	Delete(ctx context.Context, key string) error
}

// NewsTranslationStore reads and edits article translations for the admin panel.
// The service owns this contract; internal/repository/postgres implements it.
type NewsTranslationStore interface {
	ListTranslations(ctx context.Context, newsIDs []uuid.UUID) (map[uuid.UUID]map[models.Lang]*models.Translation, error)
	SaveTranslation(ctx context.Context, newsID uuid.UUID, lang models.Lang, text models.TranslationText) error
	Retranslate(ctx context.Context, newsID uuid.UUID, lang models.Lang) error
}

// TranslationNotifier wakes the background translator after an article save.
type TranslationNotifier interface {
	Notify()
}

// ImageFetcher downloads pasted image URLs for cover storage.
// The service owns this contract; internal/image/imgdownloader implements it.
type ImageFetcher interface {
	Fetch(ctx context.Context, url string) ([]byte, string, error)
}

// ImageProcessor turns an accepted photo into the stored WebP: ToWebP crops a cover to
// 1280×800, FitToWebP keeps an article photo whole.
// The service owns this contract; internal/image/imgconverter implements it.
type ImageProcessor interface {
	ToWebP(data []byte) ([]byte, error)
	FitToWebP(data []byte) ([]byte, error)
}

// NewsService implements the business rules for news articles.
type NewsService struct {
	repo    NewsRepository
	logger  *slog.Logger
	storage ImageStorage
	// mediaBases are the addresses of our stored files: the cloud's and, optionally, the server's.
	mediaBases []string
	// serverBase is the address of the files kept by the server; empty without them.
	serverBase   string
	fetcher      ImageFetcher
	media        MediaStorage
	translations NewsTranslationStore
	notifier     TranslationNotifier
	processor    ImageProcessor
}

// NewsOption customizes a NewsService.
type NewsOption func(*NewsService)

// WithServerMedia makes files under baseURL, kept by the server while the cloud storage is
// unavailable, stored files like those under publicBaseURL.
func WithServerMedia(baseURL string) NewsOption {
	return func(s *NewsService) {
		s.serverBase = baseURL
		s.mediaBases = append(s.mediaBases, baseURL)
	}
}

// NewNewsService creates a NewsService. Storage is required for cover uploads;
// a nil fetcher stores pasted image URLs as-is instead of downloading them.
// translations serves the admin translation views and edits (nil disables them);
// notifier (may be nil) is woken after every save that can queue translations.
// media stores uploaded videos and images (nil disables uploads). processor converts every
// new cover and gallery photo to WebP 1280×800; nil stores photos as they came.
func NewNewsService(
	repo NewsRepository,
	logger *slog.Logger,
	storage ImageStorage,
	media MediaStorage,
	publicBaseURL string,
	fetcher ImageFetcher,
	translations NewsTranslationStore,
	notifier TranslationNotifier,
	processor ImageProcessor,
	opts ...NewsOption,
) *NewsService {
	s := &NewsService{
		repo:         repo,
		logger:       logger,
		storage:      storage,
		media:        media,
		mediaBases:   []string{publicBaseURL},
		fetcher:      fetcher,
		translations: translations,
		notifier:     notifier,
		processor:    processor,
	}
	for _, opt := range opts {
		opt(s)
	}

	return s
}

// NewsInput is the editable article payload accepted by the service.
// Category and Status are domain enums validated by the service.
type NewsInput struct {
	// Slug is the requested article link; empty derives it from the title (create)
	// or keeps the current one (update).
	Slug     string
	Category models.Category
	Title    string
	// TabTitle is the optional browser tab title; empty falls back to the headline.
	TabTitle    string
	Description string
	Text        string
	// MetaDescription is the optional SEO description.
	MetaDescription string
	// Tags are normalized by the service: trimmed, without empty entries and case repeats.
	Tags      []string
	Language  string
	Status    models.Status
	MainEvent bool
	// Hero assigns the site-wide «Головна подія».
	Hero     bool
	CoverURL string
	// CoverCaption and CoverAuthor describe the cover.
	CoverCaption string
	CoverAuthor  string
	// CoverFileName names the stored cover file; empty keeps the automatic name.
	CoverFileName string
	Source        string
	SourceURL     string
	// Cover, when non-nil, uploads a new cover image and replaces CoverURL.
	Cover *CoverUpload
	// VideoKey names a finished direct upload; it wins over VideoURL.
	VideoKey string
	// VideoURL is a YouTube/Vimeo link or the article's current video file URL.
	// Both empty means no video.
	VideoURL string
	// VideoCaption is the optional text under the video; dropped without a video.
	VideoCaption string
	// Images is the ordered image list: pending upload keys, current image URLs
	// to keep, or image links to download, each with its caption and author.
	// Nil keeps the current images with their captions and authors.
	Images []ImageInput
	// PublishAt schedules a draft to go live at that time; nil removes the schedule.
	PublishAt *time.Time
}

// ImageInput is one requested article image with its optional caption and author.
type ImageInput struct {
	URL     string
	Caption string
	Author  string
	// FileName names the stored file; empty keeps the automatic name. A new name on a
	// stored photo moves it.
	FileName string
}

// CoverUpload is a raw cover file supplied with a create or update call.
type CoverUpload struct {
	Body        io.Reader
	Filename    string
	ContentType string
	Size        int64
}

// ListResult is a page of articles returned by the service.
// HasMore reports whether a next page exists.
type ListResult struct {
	Items   []*models.News
	Page    int
	Limit   int
	HasMore bool
}

// ArchiveImagesResult is a page of the image archive.
type ArchiveImagesResult struct {
	Items   []*models.ArchiveImage
	Page    int
	Limit   int
	HasMore bool
}

// mediaPlan is the validated media of a create or update call, ready to store.
// imageCaptions and imageAuthors follow images one to one.
type mediaPlan struct {
	cover         *coverImage
	video         videoChange
	images        []imageItem
	imageCaptions []string
	imageAuthors  []string
}

// storedMedia lists the objects a call stored, so a failed save can remove them.
type storedMedia struct {
	coverKey  string
	videoKey  string
	imageKeys []string
}

// coverImage is a cover whose bytes were read and checked before any write.
type coverImage struct {
	data        []byte
	ext         string
	contentType string
	// name is the file name the editor chose; empty means an automatic one.
	name string
}

// Create stores the article under the requested slug, or one derived from the title;
// a slug another article uses now or used before is a field error. An empty language means ua.
// The translations into the other languages are queued and the translator is notified.
// Cover, video and images are validated before the row is written; if storing them
// fails afterwards, the row is removed so no half-created article survives.
func (s *NewsService) Create(ctx context.Context, input NewsInput) (*models.News, error) {
	const fc = "newsService_Create"

	if input.Language == "" {
		input.Language = string(models.LangUA)
	}
	if err := validateNews(&input); err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	if err := s.resolveSlug(ctx, &input, nil); err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	if err := s.checkSEOUnique(ctx, uuid.Nil, input); err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	cover, err := s.prepareCover(ctx, &input, "")
	if err != nil {
		s.logFailure(ctx, "failed to prepare news cover", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	video, err := s.prepareVideo(ctx, input, nil)
	if err != nil {
		s.logFailure(ctx, "failed to prepare news video", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	_, imageCaptions, imageAuthors := splitImages(input.Images)
	images, err := s.prepareImages(ctx, input.Images, nil)
	if err != nil {
		s.logFailure(ctx, "failed to prepare news images", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	news := buildNews(input)
	news.Video = video.video
	if err := s.repo.Create(ctx, news); err != nil {
		if errors.Is(err, errs.ErrConflict) {
			err = fmt.Errorf("%w: %w", errs.NewValidationError("slug", slugTakenReason), err)
		}
		s.logFailure(ctx, "failed to create news article", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	if cover == nil && video.pendingKey == "" && len(images) == 0 {
		s.notifyTranslations()

		return news, nil
	}

	plan := mediaPlan{
		cover: cover, video: video, images: images, imageCaptions: imageCaptions, imageAuthors: imageAuthors,
	}
	stored, err := s.saveWithMedia(ctx, news, plan)
	if err != nil {
		s.logFailure(ctx, "failed to store news media, article removed", fc, err)
		if derr := s.repo.Delete(ctx, news.ID); derr != nil {
			s.logger.ErrorContext(ctx, "failed to remove half-created news article", "fc", fc, "id", news.ID, "error", derr)
		}

		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	s.releaseMedia(ctx, nil, news, stored, plan)
	s.notifyTranslations()

	return news, nil
}

// GetBySlug returns one article with its translations (when enabled) or errs.ErrNewsNotFound.
func (s *NewsService) GetBySlug(ctx context.Context, slug string) (*models.News, error) {
	const fc = "newsService_GetBySlug"

	news, err := s.repo.GetBySlug(ctx, slug)
	if err != nil {
		s.logFailure(ctx, "failed to get news article", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	if err := s.attachTranslations(ctx, news); err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return news, nil
}

// GetPublishedBySlug returns one published article in lang ("" means ua; the original
// when no translation is done) or errs.ErrNewsNotFound; an unknown lang is invalid input.
func (s *NewsService) GetPublishedBySlug(ctx context.Context, slug string, lang string) (*models.News, error) {
	const fc = "newsService_GetPublishedBySlug"

	siteLang, err := parseLang(lang)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	news, err := s.repo.GetLocalizedBySlug(ctx, slug, siteLang)
	if err != nil {
		s.logFailure(ctx, "failed to get published news article", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	if news.Status != models.StatusPublished {
		return nil, fmt.Errorf("%s: %w", fc, errs.ErrNewsNotFound)
	}

	return news, nil
}

// List returns a page of articles, optionally filtered by status and category, with their
// translations (when enabled) loaded in one query.
func (s *NewsService) List(
	ctx context.Context,
	page int,
	limit int,
	status string,
	category string,
) (*ListResult, error) {
	const fc = "newsService_List"

	limit, err := normalizePage(page, limit)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	// One extra row reveals whether a next page exists.
	filter := models.ListFilter{Limit: limit + 1, Offset: (page - 1) * limit}
	if status != "" {
		parsed := models.Status(status)
		if !parsed.Valid() {
			return nil, fmt.Errorf("%s: %w: unknown status %q", fc, errs.ErrInvalidInput, status)
		}
		filter.Status = &parsed
	}
	if category != "" {
		parsed := models.Category(category)
		if !parsed.Valid() {
			return nil, fmt.Errorf("%s: %w: unknown category %q", fc, errs.ErrInvalidInput, category)
		}
		filter.Category = &parsed
	}

	items, err := s.repo.List(ctx, filter)
	if err != nil {
		s.logFailure(ctx, "failed to list news articles", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	if err := s.attachTranslations(ctx, items...); err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return &ListResult{Items: items, Page: page, Limit: limit, HasMore: hasMore}, nil
}

// ListPublished returns a page of published articles for the public site in lang
// (see GetPublishedBySlug).
func (s *NewsService) ListPublished(
	ctx context.Context,
	page int,
	limit int,
	category string,
	lang string,
) (*ListResult, error) {
	const fc = "newsService_ListPublished"

	limit, err := normalizePage(page, limit)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	siteLang, err := parseLang(lang)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	// One extra row reveals whether a next page exists.
	filter := models.ListFilter{Lang: siteLang, Limit: limit + 1, Offset: (page - 1) * limit}
	if category != "" {
		parsed := models.Category(category)
		if !parsed.Valid() {
			return nil, fmt.Errorf("%s: %w: unknown category %q", fc, errs.ErrInvalidInput, category)
		}
		filter.Category = &parsed
	}

	items, err := s.repo.ListPublished(ctx, filter)
	if err != nil {
		s.logFailure(ctx, "failed to list published news articles", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}

	return &ListResult{Items: items, Page: page, Limit: limit, HasMore: hasMore}, nil
}

// ListHomeFeed returns a page of the home-page cards: no hero article, the newest
// other category main event first, then newest first; texts in lang (see GetPublishedBySlug).
func (s *NewsService) ListHomeFeed(ctx context.Context, page int, limit int, lang string) (*ListResult, error) {
	const fc = "newsService_ListHomeFeed"

	limit, err := normalizePage(page, limit)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	siteLang, err := parseLang(lang)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	// One extra row reveals whether a next page exists.
	filter := models.ListFilter{Lang: siteLang, Limit: limit + 1, Offset: (page - 1) * limit}
	items, err := s.repo.ListHomeFeed(ctx, filter)
	if err != nil {
		s.logFailure(ctx, "failed to list home news feed", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}

	return &ListResult{Items: items, Page: page, Limit: limit, HasMore: hasMore}, nil
}

// GetHero returns the article for the home-page hero: the assigned «Головна подія»,
// else the newest category main event. Nil means the site shows its static hero.
// Texts in lang (see GetPublishedBySlug).
func (s *NewsService) GetHero(ctx context.Context, lang string) (*models.News, error) {
	const fc = "newsService_GetHero"

	siteLang, err := parseLang(lang)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	news, err := s.repo.GetHero(ctx, siteLang)
	if errors.Is(err, errs.ErrNewsNotFound) {
		return nil, nil
	}
	if err != nil {
		s.logFailure(ctx, "failed to load home hero", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return news, nil
}

// SearchPublished returns up to limit published articles whose title in lang contains query
// (see GetPublishedBySlug).
func (s *NewsService) SearchPublished(ctx context.Context, query string, lang string, limit int) (*ListResult, error) {
	const fc = "newsService_SearchPublished"

	if limit < 1 {
		return nil, fmt.Errorf("%s: %w: limit must be at least 1", fc, errs.ErrInvalidInput)
	}
	resolvedLimit := min(limit, MaxSearchLimit)
	siteLang, err := parseLang(lang)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	trimmedQuery := strings.TrimSpace(query)
	if trimmedQuery == "" {
		return &ListResult{Items: []*models.News{}, Page: 1, Limit: resolvedLimit}, nil
	}
	if !utf8.ValidString(trimmedQuery) || strings.ContainsRune(trimmedQuery, 0) {
		return nil, fmt.Errorf("%s: %w: malformed query", fc, errs.ErrInvalidInput)
	}
	if utf8.RuneCountInString(trimmedQuery) > MaxSearchQueryLen {
		return nil, fmt.Errorf("%s: %w: query too long", fc, errs.ErrInvalidInput)
	}

	items, err := s.repo.SearchPublished(ctx, trimmedQuery, siteLang, resolvedLimit)
	if err != nil {
		s.logFailure(ctx, "failed to search published news articles", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	if len(items) == 0 {
		items = []*models.News{}
	}

	return &ListResult{Items: items, Page: 1, Limit: resolvedLimit}, nil
}

// Update applies the editable fields of an existing article. A new slug moves the
// current one into history, so old links keep opening the article.
// Translations made from a changed original are queued again and the translator is notified.
func (s *NewsService) Update(ctx context.Context, slug string, input NewsInput) (*models.News, error) {
	const fc = "newsService_Update"

	existing, err := s.repo.GetBySlug(ctx, slug)
	if err != nil {
		s.logFailure(ctx, "failed to load news article", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	if input.Status == "" {
		input.Status = existing.Status
	}
	if input.Language == "" {
		input.Language = existing.Language
	}
	if err := validateNews(&input); err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	if input.PublishAt != nil && existing.Status == models.StatusPublished {
		return nil, fmt.Errorf("%s: %w", fc,
			errs.NewValidationError("publish_at", "the article is already published"))
	}
	if err := s.resolveSlug(ctx, &input, existing); err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	if err := s.checkSEOUnique(ctx, existing.ID, input); err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	cover, err := s.prepareCover(ctx, &input, existing.CoverURL)
	if err != nil {
		s.logFailure(ctx, "failed to prepare news cover", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	video, err := s.prepareVideo(ctx, input, existing.Video)
	if err != nil {
		s.logFailure(ctx, "failed to prepare news video", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	_, imageCaptions, imageAuthors := splitImages(input.Images)
	if input.Images == nil {
		imageCaptions, imageAuthors = existing.ImageCaptions, existing.ImageAuthors
	}
	images, err := s.prepareImages(ctx, input.Images, existing.ImageURLs)
	if err != nil {
		s.logFailure(ctx, "failed to prepare news images", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	news := buildUpdated(input, existing)
	news.Video = video.video
	plan := mediaPlan{
		cover: cover, video: video, images: images, imageCaptions: imageCaptions, imageAuthors: imageAuthors,
	}
	stored, err := s.saveWithMedia(ctx, news, plan)
	if err != nil {
		if errors.Is(err, errs.ErrConflict) {
			err = fmt.Errorf("%w: %w", errs.NewValidationError("slug", slugTakenReason), err)
		}
		s.logFailure(ctx, "failed to update news article", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	s.releaseMedia(ctx, existing, news, stored, plan)
	s.notifyTranslations()

	return news, nil
}

// ListArchiveImages returns a page of the photos kept in the storage (article covers, article
// photos and archive uploads) whose article title, caption or author contains query. Without storage it is empty.
func (s *NewsService) ListArchiveImages(
	ctx context.Context,
	page int,
	limit int,
	query string,
) (*ArchiveImagesResult, error) {
	const fc = "newsService_ListArchiveImages"

	limit, err := normalizePage(page, limit)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) > MaxArchiveQueryLen {
		reason := fmt.Sprintf("the search query must be at most %d characters", MaxArchiveQueryLen)

		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("q", reason))
	}

	result := &ArchiveImagesResult{Items: []*models.ArchiveImage{}, Page: page, Limit: limit}
	var prefixes []string
	for _, base := range s.mediaBases {
		if base != "" {
			prefixes = append(prefixes, strings.TrimRight(base, "/")+"/")
		}
	}
	if s.media == nil || len(prefixes) == 0 {
		return result, nil
	}

	// One extra row reveals whether a next page exists.
	items, err := s.repo.ListArchiveImages(ctx, prefixes, query, limit+1, (page-1)*limit)
	if err != nil {
		s.logFailure(ctx, "failed to list archive images", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	if len(items) > limit {
		items, result.HasMore = items[:limit], true
	}
	result.Items = items

	return result, nil
}

// CheckSEO reports whether another article already uses title or metaDescription, and
// whether newSlug is taken by another article now or before; slug names the edited article,
// which is not compared with itself, and is empty for a new one.
func (s *NewsService) CheckSEO(
	ctx context.Context,
	title string,
	metaDescription string,
	slug string,
	newSlug string,
) (models.SEODuplicates, error) {
	const fc = "newsService_CheckSEO"

	excludeID := uuid.Nil
	if slug != "" {
		news, err := s.repo.GetBySlug(ctx, slug)
		if err != nil {
			s.logFailure(ctx, "failed to load news article", fc, err)

			return models.SEODuplicates{}, fmt.Errorf("%s: %w", fc, err)
		}
		excludeID = news.ID
	}

	var duplicates models.SEODuplicates
	title, metaDescription = strings.TrimSpace(title), strings.TrimSpace(metaDescription)
	if title != "" || metaDescription != "" {
		found, err := s.repo.FindSEODuplicates(ctx, excludeID, title, metaDescription)
		if err != nil {
			s.logFailure(ctx, "failed to check news SEO duplicates", fc, err)

			return models.SEODuplicates{}, fmt.Errorf("%s: %w", fc, err)
		}
		duplicates = found
		duplicates.Title = found.Title && title != ""
	}

	if newSlug = strings.TrimSpace(newSlug); newSlug != "" {
		taken, err := s.repo.SlugTaken(ctx, newSlug, excludeID)
		if err != nil {
			s.logFailure(ctx, "failed to check news slug", fc, err)

			return models.SEODuplicates{}, fmt.Errorf("%s: %w", fc, err)
		}
		duplicates.Slug = taken
	}

	return duplicates, nil
}

// checkSEOUnique rejects publishing or scheduling an article whose title or SEO description
// another article already uses; drafts are not checked.
func (s *NewsService) checkSEOUnique(ctx context.Context, excludeID uuid.UUID, input NewsInput) error {
	const fc = "newsService_checkSEOUnique"

	if !publishing(input) {
		return nil
	}

	duplicates, err := s.repo.FindSEODuplicates(ctx, excludeID, input.Title, input.MetaDescription)
	if err != nil {
		s.logFailure(ctx, "failed to check news SEO duplicates", fc, err)

		return fmt.Errorf("%s: %w", fc, err)
	}
	if duplicates.Title {
		return fmt.Errorf("%s: %w", fc, errs.NewValidationError("title", "another article already has this title"))
	}
	if duplicates.MetaDescription {
		return fmt.Errorf("%s: %w", fc,
			errs.NewValidationError("meta_description", "another article already has this SEO description"))
	}

	return nil
}

// resolveSlug sets input.Slug to the link the article is stored under. An empty slug derives
// one from the title for a new article and keeps the current one on update; an unchanged
// slug is not checked again, so legacy links with digits stay valid. existing is nil on create.
func (s *NewsService) resolveSlug(ctx context.Context, input *NewsInput, existing *models.News) error {
	const fc = "newsService_resolveSlug"

	input.Slug = strings.TrimSpace(input.Slug)
	excludeID := uuid.Nil
	if existing != nil {
		excludeID = existing.ID
		if input.Slug == "" || input.Slug == existing.Slug {
			input.Slug = existing.Slug

			return nil
		}
	}

	if input.Slug == "" {
		input.Slug = defaultSlug(input.Title)
		if input.Slug == "" {
			return fmt.Errorf("%s: %w", fc, errs.NewValidationError("title", "cannot derive a link from the title, set it"))
		}
	} else if err := validateSlug(input.Slug); err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}

	taken, err := s.repo.SlugTaken(ctx, input.Slug, excludeID)
	if err != nil {
		s.logFailure(ctx, "failed to check news slug", fc, err)

		return fmt.Errorf("%s: %w", fc, err)
	}
	if taken {
		return fmt.Errorf("%s: %w", fc, errs.NewValidationError("slug", slugTakenReason))
	}

	return nil
}

// SaveTranslation stores a hand-edited translation of the article in lang and returns the
// article with its translations. lang must be a site language other than the original.
func (s *NewsService) SaveTranslation(
	ctx context.Context,
	slug string,
	lang string,
	text models.TranslationText,
) (*models.News, error) {
	const fc = "newsService_SaveTranslation"

	if strings.TrimSpace(text.Title) == "" {
		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("title", "title is required"))
	}

	news, target, err := s.translationTarget(ctx, slug, lang)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	if err := validateTranslation(&text, len(news.ImageURLs), news.Video != nil); err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	if err := s.translations.SaveTranslation(ctx, news.ID, target, text); err != nil {
		s.logFailure(ctx, "failed to save news translation", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	if err := s.attachTranslations(ctx, news); err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return news, nil
}

// Retranslate queues the automatic translation of the article in lang again, dropping a
// hand edit, and returns the article with its translations.
func (s *NewsService) Retranslate(ctx context.Context, slug string, lang string) (*models.News, error) {
	const fc = "newsService_Retranslate"

	news, target, err := s.translationTarget(ctx, slug, lang)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	if err := s.translations.Retranslate(ctx, news.ID, target); err != nil {
		s.logFailure(ctx, "failed to queue news translation", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	s.notifyTranslations()

	if err := s.attachTranslations(ctx, news); err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return news, nil
}

// translationTarget loads the article and checks lang is a site language other than its original.
func (s *NewsService) translationTarget(ctx context.Context, slug string, lang string) (*models.News, models.Lang, error) {
	const fc = "newsService_translationTarget"

	if s.translations == nil {
		return nil, "", fmt.Errorf("%s: %w: translations are not configured", fc, errs.ErrServiceUnavailable)
	}
	target := models.Lang(lang)
	if !target.Valid() {
		return nil, "", fmt.Errorf("%s: %w", fc, errs.NewValidationError("lang", fmt.Sprintf("unknown language %q", lang)))
	}

	news, err := s.repo.GetBySlug(ctx, slug)
	if err != nil {
		s.logFailure(ctx, "failed to load news article", fc, err)

		return nil, "", fmt.Errorf("%s: %w", fc, err)
	}
	if string(target) == news.Language {
		return nil, "", fmt.Errorf("%s: %w", fc, errs.NewValidationError("lang", "the original language has no translation"))
	}

	return news, target, nil
}

// attachTranslations loads the translations of items in one query; a no-op when disabled.
func (s *NewsService) attachTranslations(ctx context.Context, items ...*models.News) error {
	const fc = "newsService_attachTranslations"

	if s.translations == nil || len(items) == 0 {
		return nil
	}

	ids := make([]uuid.UUID, 0, len(items))
	for _, news := range items {
		ids = append(ids, news.ID)
	}

	translations, err := s.translations.ListTranslations(ctx, ids)
	if err != nil {
		s.logFailure(ctx, "failed to load news translations", fc, err)

		return fmt.Errorf("%s: %w", fc, err)
	}

	for _, news := range items {
		news.Translations = translations[news.ID]
	}

	return nil
}

// notifyTranslations wakes the background translator after a save, when one is running.
func (s *NewsService) notifyTranslations() {
	if s.notifier != nil {
		s.notifier.Notify()
	}
}

// Delete removes an article by slug together with its owned cover, video and images.
func (s *NewsService) Delete(ctx context.Context, slug string) error {
	const fc = "newsService_Delete"

	existing, err := s.repo.GetBySlug(ctx, slug)
	if err != nil {
		s.logFailure(ctx, "failed to load news article", fc, err)

		return fmt.Errorf("%s: %w", fc, err)
	}

	if err := s.repo.Delete(ctx, existing.ID); err != nil {
		s.logFailure(ctx, "failed to delete news article", fc, err)

		return fmt.Errorf("%s: %w", fc, err)
	}

	if key, owned := s.ownedCoverKey(existing.CoverURL); owned {
		if err := s.storage.Delete(ctx, key); err != nil {
			s.logger.ErrorContext(ctx, "failed to delete news cover", "fc", fc, "key", key, "error", err)
		}
	}
	mediaKeys := s.ownedImageKeys(existing.ImageURLs)
	if key, owned := s.ownedVideoKey(existing.Video); owned {
		mediaKeys = append(mediaKeys, key)
	}
	for _, key := range mediaKeys {
		if err := s.media.Delete(ctx, key); err != nil {
			s.logger.ErrorContext(ctx, "failed to delete news media", "fc", fc, "key", key, "error", err)
		}
	}

	return nil
}

// prepareCover reads and validates the cover before any write. A newly pasted
// external image URL is downloaded and becomes the cover; currentURL (the
// article's stored cover, empty on create) is kept as is, unless the editor gave the
// stored cover a new file name: then it is moved. Nil means no cover.
func (s *NewsService) prepareCover(ctx context.Context, input *NewsInput, currentURL string) (*coverImage, error) {
	const fc = "newsService_prepareCover"

	name, err := normalizeFileName(input.CoverFileName, "cover_file_name")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	var cover *coverImage
	field := "cover"
	ownKey, ownCover := s.ownedCoverKey(currentURL)
	archiveKey, fromArchive := s.archiveKey(input.CoverURL)
	switch {
	case input.Cover != nil:
		cover, err = readCover(input.Cover)
	case fromArchive && input.CoverURL != currentURL:
		// Another article's photo is copied: a shared object would be deleted with either article.
		field = "cover_url"
		cover, err = s.downloadArchive(ctx, archiveKey, field)
		input.CoverURL = ""
	case s.fetcher != nil && input.CoverURL != currentURL && s.isExternalImageURL(input.CoverURL):
		field = "cover_url"
		cover, err = s.fetchCover(ctx, input.CoverURL)
		input.CoverURL = ""
	case ownCover && input.CoverURL == currentURL && name != "" && name != storedFileName(ownKey):
		if s.media == nil {
			return nil, fmt.Errorf("%s: %w: media storage is not configured", fc, errs.ErrServiceUnavailable)
		}
		field = "cover_file_name"
		cover, err = s.downloadArchive(ctx, ownKey, field)
		input.CoverURL = ""
	default:
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	if s.storage == nil {
		return nil, fmt.Errorf("%s: %w: cover storage is not configured", fc, errs.ErrServiceUnavailable)
	}

	if cover, err = s.toWebP(cover, field, ImageProcessor.ToWebP); err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	cover.name = name

	return cover, nil
}

// fetchCover downloads a pasted image URL and checks it is a supported image.
func (s *NewsService) fetchCover(ctx context.Context, url string) (*coverImage, error) {
	const fc = "newsService_fetchCover"

	data, mime, err := s.fetcher.Fetch(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	if len(data) > MaxCoverBytes {
		return nil, fmt.Errorf("%s: %w: image exceeds %d bytes", fc, errs.ErrPayloadTooLarge, MaxCoverBytes)
	}

	ext, ok := imageExtForMIME(mime)
	if !ok {
		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("cover_url", "unsupported image type "+mime))
	}

	return &coverImage{data: data, ext: ext, contentType: mime}, nil
}

// toWebP converts an accepted photo into the stored WebP with one of the processor's methods;
// without a processor the photo is kept as it came. A photo that cannot be decoded is a
// validation error on field.
func (s *NewsService) toWebP(
	photo *coverImage,
	field string,
	convert func(ImageProcessor, []byte) ([]byte, error),
) (*coverImage, error) {
	const fc = "newsService_toWebP"

	if s.processor == nil {
		return photo, nil
	}

	data, err := convert(s.processor, photo.data)
	switch {
	case errors.Is(err, imgconverter.ErrUnsupportedImage), errors.Is(err, imgconverter.ErrImageTooLarge):
		reason := fmt.Sprintf("image cannot be read, exceeds %d megapixels or has a side over %d pixels",
			imgconverter.MaxPixels/1_000_000, imgconverter.MaxSide)

		return nil, fmt.Errorf("%s: %w: %w", fc, errs.NewValidationError(field, reason), err)
	case err != nil:
		return nil, fmt.Errorf("%s: %w: %w", fc, errs.ErrServiceUnavailable, err)
	}

	return &coverImage{data: data, ext: "webp", contentType: "image/webp"}, nil
}

// saveWithMedia stores the new cover, video and images, then saves the article.
// A failed step removes the objects stored so far; previous media stay untouched.
func (s *NewsService) saveWithMedia(ctx context.Context, news *models.News, plan mediaPlan) (storedMedia, error) {
	const fc = "newsService_saveWithMedia"

	var stored storedMedia
	if plan.cover != nil {
		key, url, err := s.uploadCover(ctx, news.Slug, plan.cover)
		if err != nil {
			return storedMedia{}, fmt.Errorf("%s: %w", fc, err)
		}
		stored.coverKey = key
		news.CoverURL = url
	}

	if plan.video.pendingKey != "" {
		key, url, err := s.copyPending(ctx, videoUploads, news.Slug, plan.video.pendingKey, plan.video.ext)
		if err != nil {
			s.discardMedia(ctx, stored)

			return storedMedia{}, fmt.Errorf("%s: %w", fc, err)
		}
		stored.videoKey = key
		news.Video = &models.Video{Kind: models.VideoKindFile, URL: url}
	}

	imageURLs, imageKeys, err := s.storeImages(ctx, news.Slug, plan.images)
	stored.imageKeys = imageKeys
	if err != nil {
		s.discardMedia(ctx, stored)

		return storedMedia{}, fmt.Errorf("%s: %w", fc, err)
	}
	news.ImageURLs = imageURLs
	news.ImageCaptions = aligned(plan.imageCaptions, len(imageURLs))
	news.ImageAuthors = aligned(plan.imageAuthors, len(imageURLs))

	if err := s.repo.Update(ctx, news); err != nil {
		s.discardMedia(ctx, stored)

		return storedMedia{}, fmt.Errorf("%s: %w", fc, err)
	}

	return stored, nil
}

// discardMedia removes objects stored for a save that did not happen.
func (s *NewsService) discardMedia(ctx context.Context, stored storedMedia) {
	const fc = "newsService_discardMedia"

	if stored.coverKey != "" {
		if err := s.storage.Delete(ctx, stored.coverKey); err != nil {
			s.logger.ErrorContext(ctx, "failed to delete orphaned news cover",
				"fc", fc, "key", stored.coverKey, "error", err)
		}
	}
	mediaKeys := stored.imageKeys
	if stored.videoKey != "" {
		mediaKeys = append(mediaKeys, stored.videoKey)
	}
	for _, key := range mediaKeys {
		if err := s.media.Delete(ctx, key); err != nil {
			s.logger.ErrorContext(ctx, "failed to delete orphaned news media", "fc", fc, "key", key, "error", err)
		}
	}
}

// releaseMedia deletes what a successful save made obsolete: the replaced cover,
// video and dropped images of previous (nil on create) and the copied pending uploads.
func (s *NewsService) releaseMedia(
	ctx context.Context,
	previous *models.News,
	news *models.News,
	stored storedMedia,
	plan mediaPlan,
) {
	const fc = "newsService_releaseMedia"

	var obsolete []string
	if previous != nil {
		oldCover, owned := s.ownedCoverKey(previous.CoverURL)
		if owned && stored.coverKey != "" && oldCover != stored.coverKey {
			if err := s.storage.Delete(ctx, oldCover); err != nil {
				s.logger.ErrorContext(ctx, "failed to delete replaced news cover",
					"fc", fc, "key", oldCover, "error", err)
			}
		}
		oldVideo, owned := s.ownedVideoKey(previous.Video)
		if owned && (news.Video == nil || news.Video.URL != previous.Video.URL) {
			obsolete = append(obsolete, oldVideo)
		}
		for _, imageURL := range previous.ImageURLs {
			key, owned := s.ownedMediaKey(imageURL, imageUploads.articlePrefix)
			if owned && !slices.Contains(news.ImageURLs, imageURL) {
				obsolete = append(obsolete, key)
			}
		}
	}
	if plan.video.pendingKey != "" {
		obsolete = append(obsolete, plan.video.pendingKey)
	}
	for _, item := range plan.images {
		if item.pendingKey != "" {
			obsolete = append(obsolete, item.pendingKey)
		}
	}

	for _, key := range obsolete {
		if err := s.media.Delete(ctx, key); err != nil {
			s.logger.ErrorContext(ctx, "failed to delete obsolete news media", "fc", fc, "key", key, "error", err)
		}
	}
}

// uploadCover stores cover under a fresh key, or under its chosen name, and returns the key
// and its public URL. Storage failures other than rejected content are reported as unavailable.
func (s *NewsService) uploadCover(ctx context.Context, slug string, cover *coverImage) (string, string, error) {
	const fc = "newsService_uploadCover"

	var key, url string
	var err error
	if cover.name != "" {
		key, url, err = uploadNamed(ctx, s.storage.Upload, coverKeyPrefix, cover, "cover_file_name")
	} else {
		key = coverKey(slug, cover.ext)
		url, err = s.storage.Upload(ctx, key, bytes.NewReader(cover.data), cover.contentType)
	}
	if err != nil {
		if !errors.Is(err, errs.ErrInvalidInput) && !errors.Is(err, errs.ErrPayloadTooLarge) {
			err = fmt.Errorf("%w: %w", errs.ErrServiceUnavailable, err)
		}

		return "", "", fmt.Errorf("%s: upload %s: %w", fc, key, err)
	}

	return storedKey(url, key, s.mediaBases), url, nil
}

// isExternalImageURL reports pasted links pointing outside our bucket.
func (s *NewsService) isExternalImageURL(raw string) bool {
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return false
	}
	_, owned := s.ownedCoverKey(raw)

	return !owned
}

// ownedCoverKey extracts the storage key when url points at our bucket.
// Only keys under covers/ qualify: shared assets on the same host stay
// untouched, and unsafe key shapes are rejected.
func (s *NewsService) ownedCoverKey(url string) (string, bool) {
	if s.storage == nil {
		return "", false
	}

	return ownedKey(url, coverKeyPrefix, s.mediaBases)
}

// logFailure logs unexpected failures with fc. Expected outcomes (missing
// article, invalid input, conflicts) are the client's problem and stay quiet.
func (s *NewsService) logFailure(ctx context.Context, msg string, fc string, err error) {
	if errors.Is(err, errs.ErrNewsNotFound) ||
		errors.Is(err, errs.ErrInvalidInput) ||
		errors.Is(err, errs.ErrPayloadTooLarge) ||
		errors.Is(err, errs.ErrConflict) {
		return
	}

	s.logger.ErrorContext(ctx, msg, "fc", fc, "error", err)
}

// parseLang reads a public lang parameter: empty means Ukrainian, unknown is invalid input.
func parseLang(lang string) (models.Lang, error) {
	if lang == "" {
		return models.LangUA, nil
	}
	siteLang := models.Lang(lang)
	if !siteLang.Valid() {
		return "", fmt.Errorf("%w: unknown language %q", errs.ErrInvalidInput, lang)
	}

	return siteLang, nil
}

// normalizePage validates page and limit and caps limit at MaxPageLimit.
func normalizePage(page int, limit int) (int, error) {
	if page < 1 {
		return 0, fmt.Errorf("%w: page must be at least 1", errs.ErrInvalidInput)
	}
	if limit < 1 {
		return 0, fmt.Errorf("%w: limit must be at least 1", errs.ErrInvalidInput)
	}

	return min(limit, MaxPageLimit), nil
}

// splitImages splits the requested images into their URLs, captions and authors;
// nil stays nil, which keeps the current images.
func splitImages(images []ImageInput) ([]string, []string, []string) {
	if images == nil {
		return nil, nil, nil
	}

	urls := make([]string, 0, len(images))
	captions := make([]string, 0, len(images))
	authors := make([]string, 0, len(images))
	for _, image := range images {
		urls = append(urls, image.URL)
		captions = append(captions, image.Caption)
		authors = append(authors, image.Author)
	}

	return urls, captions, authors
}

// buildNews maps validated input onto a domain article.
func buildNews(input NewsInput) *models.News {
	status := models.StatusDraft
	if input.Status != "" {
		status = input.Status
	}

	now := time.Now().UTC()
	news := &models.News{
		ID:              uuid.New(),
		Slug:            input.Slug,
		Category:        input.Category,
		Title:           input.Title,
		TabTitle:        input.TabTitle,
		Description:     input.Description,
		Text:            input.Text,
		TextFormat:      models.TextFormatHTML,
		MetaDescription: input.MetaDescription,
		Tags:            input.Tags,
		Language:        input.Language,
		Status:          status,
		MainEvent:       input.MainEvent,
		Hero:            input.Hero,
		CoverURL:        input.CoverURL,
		CoverCaption:    input.CoverCaption,
		CoverAuthor:     input.CoverAuthor,
		Source:          input.Source,
		SourceURL:       input.SourceURL,
		VideoCaption:    input.VideoCaption,
		PublishAt:       input.PublishAt,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if status == models.StatusPublished {
		news.PublishedAt = &now
	}

	return news
}

// buildUpdated maps validated input onto existing, keeping the system-owned
// fields: ID, views, creation and first publication time.
func buildUpdated(input NewsInput, existing *models.News) *models.News {
	news := buildNews(input)

	news.ID = existing.ID
	news.Views = existing.Views
	news.CreatedAt = existing.CreatedAt
	news.PublishedAt = existing.PublishedAt
	if news.Status == models.StatusPublished && news.PublishedAt == nil {
		publishedAt := news.UpdatedAt
		news.PublishedAt = &publishedAt
	}
	if input.CoverURL == "" {
		news.CoverURL = existing.CoverURL
	}

	return news
}

// readCover reads an uploaded cover and checks that its content is an image
// matching the filename extension; the client's MIME type is not trusted.
func readCover(upload *CoverUpload) (*coverImage, error) {
	ext, err := coverExt(upload.Filename)
	if err != nil {
		return nil, err
	}
	if upload.Body == nil {
		return nil, errs.NewValidationError("cover", "file is empty")
	}

	data, err := io.ReadAll(io.LimitReader(upload.Body, MaxCoverBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read cover: %w", err)
	}
	if len(data) > MaxCoverBytes {
		return nil, fmt.Errorf("%w: cover exceeds %d bytes", errs.ErrPayloadTooLarge, MaxCoverBytes)
	}

	sniffed := http.DetectContentType(data)
	want, _ := ImageMIMEForExt(ext)
	if sniffed != want {
		return nil, errs.NewValidationError("cover", "file extension "+ext+" does not match content "+sniffed)
	}

	return &coverImage{data: data, ext: ext, contentType: sniffed}, nil
}

// coverExt validates the cover filename and returns its lowercase extension.
func coverExt(filename string) (string, error) {
	dotIndex := strings.LastIndex(filename, ".")
	if dotIndex < 0 || dotIndex == len(filename)-1 {
		return "", errs.NewValidationError("cover", "file must have an image extension")
	}
	ext := strings.ToLower(filename[dotIndex+1:])
	if _, ok := ImageMIMEForExt(ext); !ok {
		return "", errs.NewValidationError("cover", "unsupported image type "+ext)
	}

	return ext, nil
}

// coverKey names the storage object of a new cover upload: unique per upload.
func coverKey(slug string, ext string) string {
	suffix := make([]byte, coverKeySuffixBytes)
	_, _ = rand.Read(suffix) // crypto/rand.Read never fails; it aborts the program instead.

	return coverKeyPrefix + slug + "-" + hex.EncodeToString(suffix) + "." + ext
}

// aligned returns exactly n values: missing ones are empty, extra ones are dropped.
func aligned(values []string, n int) []string {
	result := make([]string, n)
	copy(result, values)

	return result
}

// normalizeFileName checks a stored file name the editor typed, kept as typed apart from
// surrounding spaces and a typed image extension; empty means an automatic name.
func normalizeFileName(raw string, field string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", nil
	}
	if strings.HasPrefix(name, ".") {
		return "", errs.NewValidationError(field, "the file name may not start with a dot")
	}
	if dot := strings.LastIndex(name, "."); dot > 0 {
		if _, ok := ImageMIMEForExt(name[dot+1:]); ok {
			name = strings.TrimSpace(name[:dot])
		}
	}

	switch {
	case utf8.RuneCountInString(name) > MaxFileNameLen:
		reason := fmt.Sprintf("the file name must be at most %d characters", MaxFileNameLen)

		return "", errs.NewValidationError(field, reason)
	case !utf8.ValidString(name), strings.Contains(name, ".."), strings.ContainsAny(name, `/\?#%"<>|*`),
		strings.ContainsFunc(name, unicode.IsControl):
		return "", errs.NewValidationError(field, `the file name may not contain / \ ? # % " < > | * or ..`)
	}

	return name, nil
}

// storedFileName is the file name of a storage key: its last segment without the extension.
func storedFileName(key string) string {
	base := path.Base(key)

	return strings.TrimSuffix(base, path.Ext(base))
}

// uploadNamed stores image as <prefix><image.name>.<ext>, numbering the name (-2, -3, …)
// while upload reports the key taken; past MaxFileNameAttempts it is a validation error on field.
func uploadNamed(
	ctx context.Context,
	upload func(ctx context.Context, key string, body io.Reader, contentType string) (string, error),
	prefix string,
	image *coverImage,
	field string,
) (string, string, error) {
	for attempt := 1; attempt <= MaxFileNameAttempts; attempt++ {
		key := prefix + image.name + "." + image.ext
		if attempt > 1 {
			key = fmt.Sprintf("%s%s-%d.%s", prefix, image.name, attempt, image.ext)
		}

		url, err := upload(ctx, key, bytes.NewReader(image.data), image.contentType)
		if errors.Is(err, errs.ErrConflict) {
			continue
		}

		return key, url, err
	}

	return "", "", errs.NewValidationError(field, "files with this name already exist, choose another name")
}
