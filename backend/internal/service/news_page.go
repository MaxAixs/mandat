package service

import (
	"context"
	"fmt"

	"github.com/maxaixs/mandat/backend/internal/models"
)

// PublishedPage is a published article in one language and the languages it can be read in.
type PublishedPage struct {
	// News is localized like GetPublishedBySlug; its Slug is the current one.
	News *models.News
	// Langs are the original and the done translations, in site order.
	Langs []models.Lang
}

// GetPublishedPage returns what the server needs for an article page: the article in lang
// (an old slug resolves to it) and the languages that have a text of their own.
func (s *NewsService) GetPublishedPage(ctx context.Context, slug string, lang string) (*PublishedPage, error) {
	const fc = "newsService_GetPublishedPage"

	news, err := s.GetPublishedBySlug(ctx, slug, lang)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	original, err := s.GetBySlug(ctx, news.Slug)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return &PublishedPage{News: news, Langs: textLangs(original)}, nil
}

// ListPublishedSitemap lists every published article with the languages it can be read in.
func (s *NewsService) ListPublishedSitemap(ctx context.Context) ([]models.SitemapArticle, error) {
	const fc = "newsService_ListPublishedSitemap"

	articles, err := s.repo.ListPublishedSitemap(ctx)
	if err != nil {
		s.logFailure(ctx, "failed to list sitemap articles", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return articles, nil
}

// textLangs lists the original language and every done translation of an article read
// with its translations, in site order.
func textLangs(original *models.News) []models.Lang {
	langs := make([]models.Lang, 0, len(models.Langs))
	for _, lang := range models.Langs {
		translation := original.Translations[lang]
		if string(lang) == original.Language ||
			(translation != nil && translation.Status == models.TranslationDone) {
			langs = append(langs, lang)
		}
	}

	return langs
}
