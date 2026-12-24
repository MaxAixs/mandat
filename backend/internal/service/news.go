// Package service contains the business logic of the news platform.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
)

// slugTakenReason rejects a link another article uses now or used before.
const slugTakenReason = "another article already uses this link"

// Pagination limits for news lists.
const (
	DefaultPageLimit = 20
	MaxPageLimit     = 100
)

// Limits for published-news title search.
const (
	DefaultSearchLimit = 7
	MaxSearchLimit     = 20
	MaxSearchQueryLen  = 40
)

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
	Update(ctx context.Context, news *models.News) error
	Delete(ctx context.Context, id uuid.UUID) error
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

// NewsService implements the business rules for news articles.
type NewsService struct {
	repo         NewsRepository
	logger       *slog.Logger
	media        *MediaService
	translations NewsTranslationStore
	notifier     TranslationNotifier
}

// NewNewsService creates a NewsService; media stores the covers, photos and videos of articles.
// translations serves the admin translation views and edits (nil disables them);
// notifier (may be nil) is woken after every save that can queue translations.
func NewNewsService(
	repo NewsRepository,
	logger *slog.Logger,
	media *MediaService,
	translations NewsTranslationStore,
	notifier TranslationNotifier,
) *NewsService {
	return &NewsService{repo: repo, logger: logger, media: media, translations: translations, notifier: notifier}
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
	// Author optionally names the person who wrote the article.
	Author string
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

// ListResult is a page of articles returned by the service.
// HasMore reports whether a next page exists.
type ListResult struct {
	Items   []*models.News
	Page    int
	Limit   int
	HasMore bool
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

	plan, err := s.media.prepare(ctx, mediaInput(input), models.Media{})
	if err != nil {
		s.logFailure(ctx, "failed to prepare news media", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	news := buildNews(input)
	news.Media = plan.media
	if err := s.repo.Create(ctx, news); err != nil {
		if errors.Is(err, errs.ErrConflict) {
			err = fmt.Errorf("%w: %w", errs.NewValidationError("slug", slugTakenReason), err)
		}
		s.logFailure(ctx, "failed to create news article", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	if plan.cover == nil && plan.video.pendingKey == "" && len(plan.images) == 0 {
		s.notifyTranslations()

		return news, nil
	}

	stored, err := s.saveWithMedia(ctx, news, plan)
	if err != nil {
		s.logFailure(ctx, "failed to store news media, article removed", fc, err)
		if derr := s.repo.Delete(ctx, news.ID); derr != nil {
			s.logger.ErrorContext(ctx, "failed to remove half-created news article", "fc", fc, "id", news.ID, "error", derr)
		}

		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	s.media.release(ctx, models.Media{}, news.Media, stored, plan)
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

	plan, err := s.media.prepare(ctx, mediaInput(input), existing.Media)
	if err != nil {
		s.logFailure(ctx, "failed to prepare news media", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	news := buildUpdated(input, existing)
	stored, err := s.saveWithMedia(ctx, news, plan)
	if err != nil {
		if errors.Is(err, errs.ErrConflict) {
			err = fmt.Errorf("%w: %w", errs.NewValidationError("slug", slugTakenReason), err)
		}
		s.logFailure(ctx, "failed to update news article", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	s.media.release(ctx, existing.Media, news.Media, stored, plan)
	s.notifyTranslations()

	return news, nil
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
	if err := validateTranslation(&text, len(news.Media.Images), news.Media.Video != nil); err != nil {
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

	s.media.deleteOwned(ctx, existing.Media)

	return nil
}

// saveWithMedia stores the planned media, then saves the article with it. A failed save removes
// the stored objects; previous media stay untouched.
func (s *NewsService) saveWithMedia(ctx context.Context, news *models.News, plan mediaPlan) (storedMedia, error) {
	const fc = "newsService_saveWithMedia"

	media, stored, err := s.media.store(ctx, news.Slug, plan)
	if err != nil {
		return storedMedia{}, fmt.Errorf("%s: %w", fc, err)
	}
	news.Media = media

	if err := s.repo.Update(ctx, news); err != nil {
		s.media.discard(ctx, stored)

		return storedMedia{}, fmt.Errorf("%s: %w", fc, err)
	}

	return stored, nil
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

// mediaInput picks the requested media out of validated input.
func mediaInput(input NewsInput) MediaInput {
	return MediaInput{
		Cover:         input.Cover,
		CoverURL:      input.CoverURL,
		CoverCaption:  input.CoverCaption,
		CoverAuthor:   input.CoverAuthor,
		CoverFileName: input.CoverFileName,
		VideoKey:      input.VideoKey,
		VideoURL:      input.VideoURL,
		VideoCaption:  input.VideoCaption,
		Images:        input.Images,
	}
}

// buildNews maps validated input onto a domain article without its media.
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
		Source:          input.Source,
		SourceURL:       input.SourceURL,
		Author:          input.Author,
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

	return news
}
