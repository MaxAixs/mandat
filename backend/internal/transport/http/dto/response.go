package dto

import (
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/models"
)

// NewsResponse is a news article as returned by the API.
type NewsResponse struct {
	ID          uuid.UUID      `json:"id"`
	Slug        string         `json:"slug"`
	Category    string         `json:"category"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Text        string         `json:"text"`
	Language    string         `json:"language"`
	Status      string         `json:"status"`
	Views       int64          `json:"views"`
	MainEvent   bool           `json:"main_event"`
	Hero        bool           `json:"hero"`
	ImageURL    string         `json:"image_url"`
	Source      string         `json:"source"`
	SourceURL   string         `json:"source_url"`
	Video       *VideoResponse `json:"video"`
	Images      []string       `json:"images"`
	PublishAt   *time.Time     `json:"publish_at"`
	PublishedAt *time.Time     `json:"published_at"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	// Translations are keyed by the non-original language codes; empty when disabled.
	Translations map[string]*TranslationResponse `json:"translations"`
}

// TranslationResponse is an article translation shown in the admin panel.
type TranslationResponse struct {
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Text        string    `json:"text"`
	Status      string    `json:"status"`
	Manual      bool      `json:"manual"`
	Error       string    `json:"error"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ListResponse is a page of news articles.
type ListResponse struct {
	Items   []*NewsResponse `json:"items"`
	Page    int             `json:"page"`
	Limit   int             `json:"limit"`
	HasMore bool            `json:"has_more"`
}

// PublicNewsResponse is a published article card returned by the public API.
type PublicNewsResponse struct {
	Slug        string     `json:"slug"`
	Category    string     `json:"category"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	ImageURL    string     `json:"image_url"`
	MainEvent   bool       `json:"main_event"`
	Hero        bool       `json:"hero"`
	Views       int64      `json:"views"`
	PublishedAt *time.Time `json:"published_at"`
	// Lang is the language the texts are in: the requested one, or the original as a fallback.
	Lang string `json:"lang"`
}

// PublicHeroResponse is the home-page hero article; Item is null when there is none.
type PublicHeroResponse struct {
	Item *PublicNewsResponse `json:"item"`
}

// PublicNewsListResponse is a page of published article cards.
type PublicNewsListResponse struct {
	Items   []*PublicNewsResponse `json:"items"`
	Page    int                   `json:"page"`
	Limit   int                   `json:"limit"`
	HasMore bool                  `json:"has_more"`
}

// PublicNewsDetailResponse is a published article returned by the public API.
type PublicNewsDetailResponse struct {
	Slug        string         `json:"slug"`
	Category    string         `json:"category"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	Text        string         `json:"text"`
	ImageURL    string         `json:"image_url"`
	MainEvent   bool           `json:"main_event"`
	Hero        bool           `json:"hero"`
	Source      string         `json:"source"`
	SourceURL   string         `json:"source_url"`
	Video       *VideoResponse `json:"video"`
	Images      []string       `json:"images"`
	Views       int64          `json:"views"`
	PublishedAt *time.Time     `json:"published_at"`
	// Lang is the language the texts are in: the requested one, or the original as a fallback.
	Lang string `json:"lang"`
}

// HealthResponse is the successful response of a health probe.
type HealthResponse struct {
	Status string `json:"status"`
}

// ExchangeRateResponse is one currency rate against the hryvnia.
type ExchangeRateResponse struct {
	Code string  `json:"code"`
	Rate float64 `json:"rate"`
}

// ExchangeRatesResponse is the NBU rate table served to the public site.
type ExchangeRatesResponse struct {
	Base  string                 `json:"base"`
	Date  string                 `json:"date"`
	Items []ExchangeRateResponse `json:"items"`
}

// ExchangeToRatesResponse maps domain rates onto the public payload,
// rounding each rate to two decimals in EUR, USD, GBP, PLN order.
func ExchangeToRatesResponse(rates []*models.Rate) ExchangeRatesResponse {
	items := make([]ExchangeRateResponse, 0, len(rates))

	date := ""
	for _, rate := range rates {
		if rate == nil {
			continue
		}

		if date == "" {
			date = rate.Date
		}

		items = append(items, ExchangeRateResponse{
			Code: rate.Code,
			Rate: math.Round(rate.Rate*100) / 100,
		})
	}

	return ExchangeRatesResponse{Base: "UAH", Date: date, Items: items}
}

// FuelRateResponse is one fuel price per liter.
type FuelRateResponse struct {
	Code string  `json:"code"`
	Rate float64 `json:"rate"`
}

// FuelRatesResponse is the fuel price table served to the public site.
type FuelRatesResponse struct {
	Base  string             `json:"base"`
	Unit  string             `json:"unit"`
	Date  string             `json:"date"`
	Items []FuelRateResponse `json:"items"`
}

// FuelToRatesResponse maps domain rates onto the public payload,
// rounding each price to two decimals in pinned order.
func FuelToRatesResponse(rates []*models.Rate) FuelRatesResponse {
	items := make([]FuelRateResponse, 0, len(rates))

	date := ""
	for _, rate := range rates {
		if rate == nil {
			continue
		}

		if date == "" {
			date = rate.Date
		}

		items = append(items, FuelRateResponse{
			Code: rate.Code,
			Rate: math.Round(rate.Rate*100) / 100,
		})
	}

	return FuelRatesResponse{Base: "UAH", Unit: "liter", Date: date, Items: items}
}

// NewsToPublicResponse maps a domain article onto its public card payload.
func NewsToPublicResponse(news *models.News) *PublicNewsResponse {
	if news == nil {
		return nil
	}

	return &PublicNewsResponse{
		Slug:        news.Slug,
		Category:    string(news.Category),
		Title:       news.Title,
		Description: news.Description,
		ImageURL:    news.ImageURL,
		MainEvent:   news.MainEvent,
		Hero:        news.Hero,
		Views:       news.Views,
		PublishedAt: news.PublishedAt,
		Lang:        news.Language,
	}
}

// NewsToPublicDetailResponse maps a domain article onto its public detail payload.
func NewsToPublicDetailResponse(news *models.News) *PublicNewsDetailResponse {
	if news == nil {
		return nil
	}

	return &PublicNewsDetailResponse{
		Slug:        news.Slug,
		Category:    string(news.Category),
		Title:       news.Title,
		Description: news.Description,
		Text:        news.Text,
		ImageURL:    news.ImageURL,
		MainEvent:   news.MainEvent,
		Hero:        news.Hero,
		Source:      news.Source,
		SourceURL:   news.SourceURL,
		Video:       VideoToResponse(news.Video),
		Images:      ImagesToResponse(news.ImageURLs),
		Views:       news.Views,
		PublishedAt: news.PublishedAt,
		Lang:        news.Language,
	}
}

// NewsToResponse maps a domain article onto its response payload.
func NewsToResponse(news *models.News) *NewsResponse {
	if news == nil {
		return nil
	}

	return &NewsResponse{
		ID:          news.ID,
		Slug:        news.Slug,
		Category:    string(news.Category),
		Title:       news.Title,
		Description: news.Description,
		Text:        news.Text,
		Language:    news.Language,
		Status:      string(news.Status),
		Views:       news.Views,
		MainEvent:   news.MainEvent,
		Hero:        news.Hero,
		ImageURL:    news.ImageURL,
		Source:      news.Source,
		SourceURL:   news.SourceURL,
		Video:       VideoToResponse(news.Video),
		Images:      ImagesToResponse(news.ImageURLs),
		PublishAt:   news.PublishAt,
		PublishedAt: news.PublishedAt,
		CreatedAt:   news.CreatedAt,
		UpdatedAt:   news.UpdatedAt,

		Translations: TranslationsToResponse(news.Translations),
	}
}

// TranslationsToResponse maps the article translations onto a JSON object keyed by language;
// none gives an empty object.
func TranslationsToResponse(translations map[models.Lang]*models.Translation) map[string]*TranslationResponse {
	result := make(map[string]*TranslationResponse, len(translations))
	for lang, translation := range translations {
		result[string(lang)] = &TranslationResponse{
			Title:       translation.Title,
			Description: translation.Description,
			Text:        translation.Text,
			Status:      string(translation.Status),
			Manual:      translation.Manual,
			Error:       translation.Error,
			UpdatedAt:   translation.UpdatedAt,
		}
	}

	return result
}
