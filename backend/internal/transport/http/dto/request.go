// Package dto contains the request and response payloads of the HTTP API.
package dto

import (
	"time"

	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/service"
)

// NewsRequest is the body of create and update requests.
// Business rules (published text, rubrics) live in the service; the slug is derived from the title.
type NewsRequest struct {
	// Slug is the requested article link; empty derives it from the title or keeps the current one.
	Slug        string `json:"slug"`
	Category    string `json:"category" binding:"required"`
	Title       string `json:"title" binding:"required"`
	TabTitle    string `json:"tab_title"`
	Description string `json:"description"`
	Text        string `json:"text"`
	// MetaDescription is the optional SEO description.
	MetaDescription string   `json:"meta_description"`
	Tags            []string `json:"tags"`
	Language        string   `json:"language"`
	Status          string   `json:"status"`
	MainEvent       bool     `json:"main_event"`
	Hero            bool     `json:"hero"`
	CoverURL        string   `json:"cover_url"`
	CoverCaption    string   `json:"cover_caption"`
	CoverAuthor     string   `json:"cover_author"`
	// CoverFileName names the stored cover file; empty keeps the automatic name.
	CoverFileName string `json:"cover_file_name"`
	Source        string `json:"source"`
	SourceURL     string `json:"source_url"`
	Author        string `json:"author"`
	VideoKey      string `json:"video_key"`
	VideoURL      string `json:"video_url"`
	VideoCaption  string `json:"video_caption"`
	// Images is the ordered image list; a missing key (nil) keeps the current images.
	Images []ImageRequest `json:"images"`
	// PublishAt (RFC 3339) schedules a draft; null or a missing key means not scheduled.
	PublishAt *time.Time `json:"publish_at"`
}

// ToInput maps the request body onto the service input.
func (r NewsRequest) ToInput() service.NewsInput {
	return service.NewsInput{
		Slug:            r.Slug,
		Category:        models.Category(r.Category),
		Title:           r.Title,
		TabTitle:        r.TabTitle,
		Description:     r.Description,
		Text:            r.Text,
		MetaDescription: r.MetaDescription,
		Tags:            r.Tags,
		Language:        r.Language,
		Status:          models.Status(r.Status),
		MainEvent:       r.MainEvent,
		Hero:            r.Hero,
		CoverURL:        r.CoverURL,
		CoverCaption:    r.CoverCaption,
		CoverAuthor:     r.CoverAuthor,
		CoverFileName:   r.CoverFileName,
		Source:          r.Source,
		SourceURL:       r.SourceURL,
		Author:          r.Author,
		VideoKey:        r.VideoKey,
		VideoURL:        r.VideoURL,
		VideoCaption:    r.VideoCaption,
		Images:          imagesToInput(r.Images),
		PublishAt:       r.PublishAt,
	}
}

// ImageRequest is one requested article image: a pending upload key, a current image URL
// or an image link, with its optional caption and author.
type ImageRequest struct {
	URL     string `json:"url"`
	Caption string `json:"caption"`
	Author  string `json:"author"`
	// FileName names the stored file; a new name on a stored photo moves it.
	FileName string `json:"file_name"`
}

// TranslationRequest is the body of a hand-edited translation.
type TranslationRequest struct {
	Title           string   `json:"title" binding:"required"`
	TabTitle        string   `json:"tab_title"`
	Description     string   `json:"description"`
	Text            string   `json:"text"`
	MetaDescription string   `json:"meta_description"`
	Tags            []string `json:"tags"`
	CoverCaption    string   `json:"cover_caption"`
	// ImageCaptions hold one caption per article image, in order.
	ImageCaptions []string `json:"image_captions"`
	VideoCaption  string   `json:"video_caption"`
}

// ToText maps the request body onto the translatable article text.
func (r TranslationRequest) ToText() models.TranslationText {
	return models.TranslationText{
		Title: r.Title, TabTitle: r.TabTitle, Description: r.Description, Text: r.Text, MetaDescription: r.MetaDescription,
		Tags: r.Tags, CoverCaption: r.CoverCaption, ImageCaptions: r.ImageCaptions, VideoCaption: r.VideoCaption,
	}
}

// imagesToInput maps the requested images onto the service input; nil stays nil.
func imagesToInput(images []ImageRequest) []service.ImageInput {
	if images == nil {
		return nil
	}

	input := make([]service.ImageInput, 0, len(images))
	for _, image := range images {
		input = append(input, service.ImageInput{
			URL: image.URL, Caption: image.Caption, Author: image.Author, FileName: image.FileName,
		})
	}

	return input
}

// SEOCheckRequest asks whether another article already uses the title, the SEO description or
// the requested link NewSlug; Slug names the edited article and is empty for a new one.
type SEOCheckRequest struct {
	Title           string `json:"title"`
	MetaDescription string `json:"meta_description"`
	Slug            string `json:"slug"`
	NewSlug         string `json:"new_slug"`
}
