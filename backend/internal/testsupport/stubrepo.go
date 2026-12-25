// Package testsupport provides in-memory test doubles shared by test packages.
package testsupport

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
)

// StubRepo is an in-memory implementation of the news repository.
type StubRepo struct {
	Items     map[uuid.UUID]*models.News
	Conflicts map[string]bool
	// SlugHistory maps a replaced slug to the article that used it.
	SlugHistory         map[string]uuid.UUID
	CreateErr           error
	GetErr              error
	ListErr             error
	ListPublishedErr    error
	ListHomeFeedErr     error
	GetHeroErr          error
	SearchErr           error
	UpdateErr           error
	DeleteErr           error
	CreateCalls         int
	LastFilter          models.ListFilter
	LastPublishedFilter models.ListFilter
	LastHomeFeedFilter  models.ListFilter
	LastSearchQuery     string
	LastSearchLimit     int
	// Last*Lang record the language of the localized reads; the stub returns originals.
	LastHeroLang      models.Lang
	LastSearchLang    models.Lang
	LastLocalizedLang models.Lang
	// ArchiveUploads are the photos added to the archive itself; AddArchiveErr fails adding one.
	ArchiveUploads []*models.ArchiveImage
	AddArchiveErr  error
	// ArchiveDeleteURLs records the DeleteArchiveImage calls; DeleteArchiveErr fails them.
	ArchiveDeleteURLs []string
	DeleteArchiveErr  error
	// LastArchivePrefixes and LastArchiveQuery record the last ListArchiveImages call.
	LastArchivePrefixes []string
	LastArchiveQuery    string
}

// NewStubRepo creates an empty StubRepo.
func NewStubRepo() *StubRepo {
	return &StubRepo{
		Items:       map[uuid.UUID]*models.News{},
		Conflicts:   map[string]bool{},
		SlugHistory: map[string]uuid.UUID{},
	}
}

// Create stores the article, unless the slug is marked as conflicting.
func (s *StubRepo) Create(_ context.Context, news *models.News) error {
	s.CreateCalls++
	if s.CreateErr != nil {
		return s.CreateErr
	}
	if s.Conflicts[news.Slug] {
		return errs.ErrConflict
	}

	if news.ID == uuid.Nil {
		news.ID = uuid.New()
	}
	selectsFlags := news.MainEvent || news.Hero
	if news.Status == models.StatusPublished && selectsFlags {
		for _, item := range s.Items {
			if item.Status != models.StatusPublished {
				continue
			}
			if news.MainEvent && item.Category == news.Category {
				item.MainEvent = false
			}
			if news.Hero {
				item.Hero = false
			}
		}
	}
	stored := *news
	s.Items[news.ID] = &stored

	return nil
}

// GetBySlug returns a stored article or errs.ErrNewsNotFound.
func (s *StubRepo) GetBySlug(_ context.Context, slug string) (*models.News, error) {
	if s.GetErr != nil {
		return nil, s.GetErr
	}

	for _, item := range s.Items {
		if item.Slug == slug {
			copied := *item
			return &copied, nil
		}
	}

	return nil, errs.ErrNewsNotFound
}

// GetLocalizedBySlug returns the stored original as if no translation were done;
// an old slug resolves to the article that used it.
func (s *StubRepo) GetLocalizedBySlug(ctx context.Context, slug string, lang models.Lang) (*models.News, error) {
	s.LastLocalizedLang = lang

	news, err := s.GetBySlug(ctx, slug)
	if !errors.Is(err, errs.ErrNewsNotFound) {
		return news, err
	}
	if id, ok := s.SlugHistory[slug]; ok {
		return s.GetByID(ctx, id)
	}

	return nil, err
}

// GetByID returns a stored article or errs.ErrNewsNotFound.
func (s *StubRepo) GetByID(_ context.Context, id uuid.UUID) (*models.News, error) {
	if s.GetErr != nil {
		return nil, s.GetErr
	}

	item, ok := s.Items[id]
	if !ok {
		return nil, errs.ErrNewsNotFound
	}
	copied := *item

	return &copied, nil
}

// List returns a page of stored articles.
func (s *StubRepo) List(_ context.Context, filter models.ListFilter) ([]*models.News, error) {
	s.LastFilter = filter
	if s.ListErr != nil {
		return nil, s.ListErr
	}

	matched := []*models.News{}
	for _, item := range s.Items {
		if filter.Status != nil && item.Status != *filter.Status {
			continue
		}
		if filter.Category != nil && item.Category != *filter.Category {
			continue
		}
		matched = append(matched, item)
	}
	sort.Slice(matched, func(i, j int) bool {
		return matched[i].ID.String() > matched[j].ID.String()
	})

	offset := filter.Offset
	if offset > len(matched) {
		offset = len(matched)
	}
	end := offset + filter.Limit
	if end > len(matched) {
		end = len(matched)
	}

	return matched[offset:end], nil
}

// ListPublished returns a page of published articles, newest publication first.
func (s *StubRepo) ListPublished(_ context.Context, filter models.ListFilter) ([]*models.News, error) {
	s.LastPublishedFilter = filter
	if s.ListPublishedErr != nil {
		return nil, s.ListPublishedErr
	}

	matched := []*models.News{}
	for _, item := range s.Items {
		if item.Status != models.StatusPublished {
			continue
		}
		if filter.Category != nil && item.Category != *filter.Category {
			continue
		}
		matched = append(matched, item)
	}
	sort.Slice(matched, func(i, j int) bool {
		if filter.Category != nil && matched[i].MainEvent != matched[j].MainEvent {
			return matched[i].MainEvent
		}

		return newerFirst(matched[i], matched[j])
	})

	return window(matched, filter), nil
}

// ListPublishedSitemap lists published articles with their original and done translation languages.
func (s *StubRepo) ListPublishedSitemap(_ context.Context) ([]models.SitemapArticle, error) {
	if s.ListPublishedErr != nil {
		return nil, s.ListPublishedErr
	}

	entries := []models.SitemapArticle{}
	for _, item := range s.publishedNewestFirst() {
		langs := []models.Lang{models.Lang(item.Language)}
		titles := map[models.Lang]string{models.Lang(item.Language): item.Title}
		for _, lang := range models.Langs {
			if lang == models.Lang(item.Language) || string(lang) == item.Language {
				continue
			}
			if translation := item.Translations[lang]; translation != nil && translation.Status == models.TranslationDone {
				langs = append(langs, lang)
				titles[lang] = translation.Title
			}
		}
		entries = append(entries, models.SitemapArticle{
			Slug: item.Slug, Langs: langs, Titles: titles,
			PublishedAt: item.PublishedAt, UpdatedAt: item.UpdatedAt,
		})
	}

	return entries, nil
}

// ListHomeFeed returns the home-page cards: published articles without the hero
// pick, the newest other main event first, then newest first.
func (s *StubRepo) ListHomeFeed(_ context.Context, filter models.ListFilter) ([]*models.News, error) {
	s.LastHomeFeedFilter = filter
	if s.ListHomeFeedErr != nil {
		return nil, s.ListHomeFeedErr
	}

	published := s.publishedNewestFirst()
	hero := heroPick(published)

	var lead *models.News
	for _, item := range published {
		if item.MainEvent && item != hero {
			lead = item
			break
		}
	}

	feed := []*models.News{}
	if lead != nil {
		feed = append(feed, lead)
	}
	for _, item := range published {
		if item != hero && item != lead {
			feed = append(feed, item)
		}
	}

	return window(feed, filter), nil
}

// GetHero returns the hero pick or errs.ErrNewsNotFound.
func (s *StubRepo) GetHero(_ context.Context, lang models.Lang) (*models.News, error) {
	s.LastHeroLang = lang
	if s.GetHeroErr != nil {
		return nil, s.GetHeroErr
	}

	hero := heroPick(s.publishedNewestFirst())
	if hero == nil {
		return nil, errs.ErrNewsNotFound
	}

	return hero, nil
}

// publishedNewestFirst lists published articles, newest publication first.
func (s *StubRepo) publishedNewestFirst() []*models.News {
	published := []*models.News{}
	for _, item := range s.Items {
		if item.Status == models.StatusPublished {
			published = append(published, item)
		}
	}
	sort.Slice(published, func(i, j int) bool { return newerFirst(published[i], published[j]) })

	return published
}

// SearchPublished returns published articles whose title contains query, newest first.
func (s *StubRepo) SearchPublished(
	_ context.Context,
	query string,
	lang models.Lang,
	limit int,
) ([]*models.News, error) {
	s.LastSearchLang = lang
	s.LastSearchQuery = query
	s.LastSearchLimit = limit
	if s.SearchErr != nil {
		return nil, s.SearchErr
	}

	needle := strings.ToLower(query)
	matched := []*models.News{}
	for _, item := range s.Items {
		if item.Status != models.StatusPublished {
			continue
		}
		if !strings.Contains(strings.ToLower(item.Title), needle) {
			continue
		}
		matched = append(matched, item)
	}
	sort.Slice(matched, func(i, j int) bool {
		if matched[i].PublishedAt == nil {
			return false
		}
		if matched[j].PublishedAt == nil {
			return true
		}
		if matched[i].PublishedAt.Equal(*matched[j].PublishedAt) {
			return matched[i].ID.String() > matched[j].ID.String()
		}

		return matched[i].PublishedAt.After(*matched[j].PublishedAt)
	})
	if limit < 0 {
		limit = 0
	}
	if len(matched) > limit {
		matched = matched[:limit]
	}

	return matched, nil
}

// Update replaces a stored article.
func (s *StubRepo) Update(_ context.Context, news *models.News) error {
	if s.UpdateErr != nil {
		return s.UpdateErr
	}
	if _, ok := s.Items[news.ID]; !ok {
		return errs.ErrNewsNotFound
	}
	selectsFlags := news.MainEvent || news.Hero
	if news.Status == models.StatusPublished && selectsFlags {
		for _, item := range s.Items {
			if item.Status != models.StatusPublished {
				continue
			}
			if news.MainEvent && item.Category == news.Category {
				item.MainEvent = false
			}
			if news.Hero {
				item.Hero = false
			}
		}
	}

	if previous := s.Items[news.ID].Slug; previous != news.Slug {
		delete(s.SlugHistory, news.Slug)
		s.SlugHistory[previous] = news.ID
	}

	stored := *news
	s.Items[news.ID] = &stored

	return nil
}

// SlugTaken reports a slug that another article uses now or used before.
func (s *StubRepo) SlugTaken(_ context.Context, slug string, excludeID uuid.UUID) (bool, error) {
	for id, item := range s.Items {
		if id != excludeID && item.Slug == slug {
			return true, nil
		}
	}
	owner, ok := s.SlugHistory[slug]

	return ok && owner != excludeID, nil
}

// ListArchiveImages lists the covers and photos under urlPrefixes whose article title, caption
// or author contains query (case-insensitive): newest article first, cover before photos.
// ListErr fails it.
func (s *StubRepo) ListArchiveImages(
	_ context.Context,
	urlPrefixes []string,
	query string,
	limit int,
	offset int,
) ([]*models.ArchiveImage, error) {
	s.LastArchivePrefixes, s.LastArchiveQuery = urlPrefixes, query
	if s.ListErr != nil {
		return nil, s.ListErr
	}

	articles := make([]*models.News, 0, len(s.Items))
	for _, item := range s.Items {
		articles = append(articles, item)
	}
	sort.Slice(articles, func(i, j int) bool {
		if !articles[i].CreatedAt.Equal(articles[j].CreatedAt) {
			return articles[i].CreatedAt.After(articles[j].CreatedAt)
		}
		return articles[i].ID.String() < articles[j].ID.String()
	})

	var images []*models.ArchiveImage
	for _, news := range articles {
		candidates := []*models.ArchiveImage{archiveImage(news, models.ArchiveKindCover, news.Media.Cover)}
		for _, photo := range news.Media.Images {
			candidates = append(candidates, archiveImage(news, models.ArchiveKindImage, photo))
		}
		for _, image := range candidates {
			stored := slices.ContainsFunc(urlPrefixes, func(prefix string) bool {
				return strings.HasPrefix(image.URL, prefix)
			})
			if stored && archiveMatches(image, query) {
				images = append(images, image)
			}
		}
	}

	for _, image := range s.ArchiveUploads {
		stored := slices.ContainsFunc(urlPrefixes, func(prefix string) bool {
			return strings.HasPrefix(image.URL, prefix)
		})
		if stored && archiveMatches(image, query) {
			images = append(images, image)
		}
	}
	sort.SliceStable(images, func(i, j int) bool { return images[i].NewsCreatedAt.After(images[j].NewsCreatedAt) })

	start := min(offset, len(images))
	end := min(start+limit, len(images))

	return images[start:end], nil
}

// AddArchiveImage records a photo added to the archive; AddArchiveErr fails it.
func (s *StubRepo) AddArchiveImage(_ context.Context, image *models.ArchiveImage) error {
	if s.AddArchiveErr != nil {
		return s.AddArchiveErr
	}
	image.NewsCreatedAt = time.Now().UTC()
	s.ArchiveUploads = append(s.ArchiveUploads, image)

	return nil
}

// DeleteArchiveImage removes the archive upload with that URL; article photos are not uploads.
func (s *StubRepo) DeleteArchiveImage(_ context.Context, url string) error {
	s.ArchiveDeleteURLs = append(s.ArchiveDeleteURLs, url)
	if s.DeleteArchiveErr != nil {
		return s.DeleteArchiveErr
	}
	index := slices.IndexFunc(s.ArchiveUploads, func(image *models.ArchiveImage) bool { return image.URL == url })
	if index < 0 {
		return errs.ErrArchiveImageNotFound
	}
	s.ArchiveUploads = slices.Delete(s.ArchiveUploads, index, index+1)

	return nil
}

// Delete removes a stored article.
func (s *StubRepo) Delete(_ context.Context, id uuid.UUID) error {
	if s.DeleteErr != nil {
		return s.DeleteErr
	}
	if _, ok := s.Items[id]; !ok {
		return errs.ErrNewsNotFound
	}

	delete(s.Items, id)
	for slug, owner := range s.SlugHistory {
		if owner == id {
			delete(s.SlugHistory, slug)
		}
	}

	return nil
}

// FindSEODuplicates reports another stored article with the same title or non-empty
// SEO description, ignoring case and repeated whitespace like the Postgres query.
func (s *StubRepo) FindSEODuplicates(
	_ context.Context,
	excludeID uuid.UUID,
	title string,
	metaDescription string,
) (models.SEODuplicates, error) {
	var duplicates models.SEODuplicates
	titleKey, metaKey := seoKey(title), seoKey(metaDescription)
	for id, item := range s.Items {
		if id == excludeID {
			continue
		}
		duplicates.Title = duplicates.Title || seoKey(item.Title) == titleKey
		duplicates.MetaDescription = duplicates.MetaDescription ||
			(metaKey != "" && seoKey(item.MetaDescription) == metaKey)
	}

	return duplicates, nil
}

// newerFirst orders by publication time, newest first, then by ID like the SQL.
func newerFirst(a *models.News, b *models.News) bool {
	if a.PublishedAt == nil {
		return false
	}
	if b.PublishedAt == nil {
		return true
	}
	if a.PublishedAt.Equal(*b.PublishedAt) {
		return a.ID.String() > b.ID.String()
	}

	return a.PublishedAt.After(*b.PublishedAt)
}

// window applies the filter's offset and limit.
func window(items []*models.News, filter models.ListFilter) []*models.News {
	offset := min(filter.Offset, len(items))
	end := min(offset+filter.Limit, len(items))

	return items[offset:end]
}

// heroPick is the assigned hero, else the newest main event, among newest-first items.
func heroPick(newestFirst []*models.News) *models.News {
	for _, item := range newestFirst {
		if item.Hero {
			return item
		}
	}
	for _, item := range newestFirst {
		if item.MainEvent {
			return item
		}
	}

	return nil
}

// seoKey normalizes a text for the SEO uniqueness comparison.
func seoKey(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

// archiveImage describes one stored photo of news.
func archiveImage(news *models.News, kind models.ArchiveKind, photo models.Photo) *models.ArchiveImage {
	return &models.ArchiveImage{
		URL: photo.URL, Kind: kind, Caption: photo.Caption, Author: photo.Author,
		NewsSlug: news.Slug, NewsTitle: news.Title, NewsCreatedAt: news.CreatedAt,
	}
}

// archiveMatches reports an empty query or one found in the title, caption or author.
func archiveMatches(image *models.ArchiveImage, query string) bool {
	query = strings.ToLower(query)
	for _, text := range []string{image.NewsTitle, image.Caption, image.Author} {
		if strings.Contains(strings.ToLower(text), query) {
			return true
		}
	}

	return false
}
