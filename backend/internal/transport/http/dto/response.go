package dto

import (
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/service"
)

// NewsResponse is a news article as returned by the API.
type NewsResponse struct {
	ID          uuid.UUID `json:"id"`
	Slug        string    `json:"slug"`
	Category    string    `json:"category"`
	Title       string    `json:"title"`
	TabTitle    string    `json:"tab_title"`
	Description string    `json:"description"`
	Text        string    `json:"text"`
	// MetaDescription is the optional SEO description; empty means the description is used.
	MetaDescription string          `json:"meta_description"`
	Tags            []string        `json:"tags"`
	Language        string          `json:"language"`
	Status          string          `json:"status"`
	Views           int64           `json:"views"`
	MainEvent       bool            `json:"main_event"`
	Hero            bool            `json:"hero"`
	CoverURL        string          `json:"cover_url"`
	CoverCaption    string          `json:"cover_caption"`
	CoverAuthor     string          `json:"cover_author"`
	Source          string          `json:"source"`
	SourceURL       string          `json:"source_url"`
	Author          string          `json:"author"`
	Video           *VideoResponse  `json:"video"`
	VideoCaption    string          `json:"video_caption"`
	Images          []ImageResponse `json:"images"`
	PublishAt       *time.Time      `json:"publish_at"`
	PublishedAt     *time.Time      `json:"published_at"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
	// Translations are keyed by the non-original language codes; empty when disabled.
	Translations map[string]*TranslationResponse `json:"translations"`
}

// TranslationResponse is an article translation shown in the admin panel.
type TranslationResponse struct {
	Title           string    `json:"title"`
	TabTitle        string    `json:"tab_title"`
	Description     string    `json:"description"`
	Text            string    `json:"text"`
	MetaDescription string    `json:"meta_description"`
	Tags            []string  `json:"tags"`
	CoverCaption    string    `json:"cover_caption"`
	ImageCaptions   []string  `json:"image_captions"`
	VideoCaption    string    `json:"video_caption"`
	Status          string    `json:"status"`
	Manual          bool      `json:"manual"`
	Error           string    `json:"error"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// SEOCheckResponse tells which SEO texts and link another article already uses.
type SEOCheckResponse struct {
	TitleTaken           bool `json:"title_taken"`
	MetaDescriptionTaken bool `json:"meta_description_taken"`
	SlugTaken            bool `json:"slug_taken"`
}

// ListResponse is a page of news articles.
type ListResponse struct {
	Items   []*NewsResponse `json:"items"`
	Page    int             `json:"page"`
	Limit   int             `json:"limit"`
	HasMore bool            `json:"has_more"`
}

// ArchiveImageResponse is one stored photo of the admin image archive.
type ArchiveImageResponse struct {
	URL           string    `json:"url"`
	Kind          string    `json:"kind"`
	Caption       string    `json:"caption"`
	Author        string    `json:"author"`
	NewsSlug      string    `json:"news_slug"`
	NewsTitle     string    `json:"news_title"`
	NewsCreatedAt time.Time `json:"news_created_at"`
}

// ArchiveImagesResponse is a page of the admin image archive.
type ArchiveImagesResponse struct {
	Items   []*ArchiveImageResponse `json:"items"`
	Page    int                     `json:"page"`
	Limit   int                     `json:"limit"`
	HasMore bool                    `json:"has_more"`
}

// ArchiveImagesToResponse maps a page of the image archive onto its response.
func ArchiveImagesToResponse(result *service.ArchiveImagesResult) ArchiveImagesResponse {
	items := make([]*ArchiveImageResponse, 0, len(result.Items))
	for _, image := range result.Items {
		items = append(items, archiveImageToResponse(image))
	}

	return ArchiveImagesResponse{Items: items, Page: result.Page, Limit: result.Limit, HasMore: result.HasMore}
}

// AddedArchiveImageResponse is a photo just added to the archive. StoredOn is "server" while the
// cloud storage is unavailable, otherwise "cloud".
type AddedArchiveImageResponse struct {
	*ArchiveImageResponse
	StoredOn string `json:"stored_on"`
}

// AddedArchiveImageToResponse maps a photo added to the archive onto its response.
func AddedArchiveImageToResponse(added *service.AddedArchiveImage) AddedArchiveImageResponse {
	return AddedArchiveImageResponse{
		ArchiveImageResponse: archiveImageToResponse(added.Image),
		StoredOn:             storedOn(added.OnServer),
	}
}

func archiveImageToResponse(image *models.ArchiveImage) *ArchiveImageResponse {
	return &ArchiveImageResponse{
		URL:           image.URL,
		Kind:          string(image.Kind),
		Caption:       image.Caption,
		Author:        image.Author,
		NewsSlug:      image.NewsSlug,
		NewsTitle:     image.NewsTitle,
		NewsCreatedAt: image.NewsCreatedAt,
	}
}

// PublicNewsResponse is a published article card returned by the public API.
type PublicNewsResponse struct {
	Slug        string     `json:"slug"`
	Category    string     `json:"category"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	CoverURL    string     `json:"cover_url"`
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
	Slug        string `json:"slug"`
	Category    string `json:"category"`
	Title       string `json:"title"`
	TabTitle    string `json:"tab_title"`
	Description string `json:"description"`
	Text        string `json:"text"`
	// MetaDescription is the optional SEO description; empty means the description is used.
	MetaDescription string          `json:"meta_description"`
	Tags            []string        `json:"tags"`
	CoverURL        string          `json:"cover_url"`
	CoverCaption    string          `json:"cover_caption"`
	CoverAuthor     string          `json:"cover_author"`
	MainEvent       bool            `json:"main_event"`
	Hero            bool            `json:"hero"`
	Source          string          `json:"source"`
	SourceURL       string          `json:"source_url"`
	Author          string          `json:"author"`
	Video           *VideoResponse  `json:"video"`
	Images          []ImageResponse `json:"images"`
	Views           int64           `json:"views"`
	PublishedAt     *time.Time      `json:"published_at"`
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
		CoverURL:    news.Media.Cover.URL,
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
		Slug:            news.Slug,
		Category:        string(news.Category),
		Title:           news.Title,
		TabTitle:        news.TabTitle,
		Description:     news.Description,
		Text:            news.Text,
		MetaDescription: news.MetaDescription,
		Tags:            StringsToResponse(news.Tags),
		CoverURL:        news.Media.Cover.URL,
		CoverCaption:    news.Media.Cover.Caption,
		CoverAuthor:     news.Media.Cover.Author,
		MainEvent:       news.MainEvent,
		Hero:            news.Hero,
		Source:          news.Source,
		SourceURL:       news.SourceURL,
		Author:          news.Author,
		Video:           VideoToResponse(news.Media.Video),
		Images:          ImagesToResponse(news.Media.Images),
		Views:           news.Views,
		PublishedAt:     news.PublishedAt,
		Lang:            news.Language,
	}
}

// NewsToResponse maps a domain article onto its response payload.
func NewsToResponse(news *models.News) *NewsResponse {
	if news == nil {
		return nil
	}

	videoCaption := ""
	if news.Media.Video != nil {
		videoCaption = news.Media.Video.Caption
	}

	return &NewsResponse{
		ID:              news.ID,
		Slug:            news.Slug,
		Category:        string(news.Category),
		Title:           news.Title,
		TabTitle:        news.TabTitle,
		Description:     news.Description,
		Text:            news.Text,
		MetaDescription: news.MetaDescription,
		Tags:            StringsToResponse(news.Tags),
		Language:        news.Language,
		Status:          string(news.Status),
		Views:           news.Views,
		MainEvent:       news.MainEvent,
		Hero:            news.Hero,
		CoverURL:        news.Media.Cover.URL,
		CoverCaption:    news.Media.Cover.Caption,
		CoverAuthor:     news.Media.Cover.Author,
		Source:          news.Source,
		SourceURL:       news.SourceURL,
		Author:          news.Author,
		Video:           VideoToResponse(news.Media.Video),
		VideoCaption:    videoCaption,
		Images:          ImagesToResponse(news.Media.Images),
		PublishAt:       news.PublishAt,
		PublishedAt:     news.PublishedAt,
		CreatedAt:       news.CreatedAt,
		UpdatedAt:       news.UpdatedAt,

		Translations: TranslationsToResponse(news.Translations),
	}
}

// TranslationsToResponse maps the article translations onto a JSON object keyed by language;
// none gives an empty object.
func TranslationsToResponse(translations map[models.Lang]*models.Translation) map[string]*TranslationResponse {
	result := make(map[string]*TranslationResponse, len(translations))
	for lang, translation := range translations {
		result[string(lang)] = &TranslationResponse{
			Title:           translation.Title,
			TabTitle:        translation.TabTitle,
			Description:     translation.Description,
			Text:            translation.Text,
			MetaDescription: translation.MetaDescription,
			Tags:            StringsToResponse(translation.Tags),
			CoverCaption:    translation.CoverCaption,
			ImageCaptions:   StringsToResponse(translation.ImageCaptions),
			VideoCaption:    translation.VideoCaption,
			Status:          string(translation.Status),
			Manual:          translation.Manual,
			Error:           translation.Error,
			UpdatedAt:       translation.UpdatedAt,
		}
	}

	return result
}
