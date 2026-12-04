// Package testsupport provides in-memory test doubles shared by test packages.
package testsupport

import (
	"context"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
)

// StubRepo is an in-memory implementation of the news repository.
type StubRepo struct {
	Items               map[uuid.UUID]*models.News
	Conflicts           map[string]bool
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
}

// NewStubRepo creates an empty StubRepo.
func NewStubRepo() *StubRepo {
	return &StubRepo{
		Items:     map[uuid.UUID]*models.News{},
		Conflicts: map[string]bool{},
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

// GetLocalizedBySlug returns the stored original as if no translation were done.
func (s *StubRepo) GetLocalizedBySlug(ctx context.Context, slug string, lang models.Lang) (*models.News, error) {
	s.LastLocalizedLang = lang

	return s.GetBySlug(ctx, slug)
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

	stored := *news
	s.Items[news.ID] = &stored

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

	return nil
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
