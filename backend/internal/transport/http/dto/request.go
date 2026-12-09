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
	Category    string `json:"category" binding:"required"`
	Title       string `json:"title" binding:"required"`
	Description string `json:"description"`
	Text        string `json:"text"`
	Language    string `json:"language"`
	Status      string `json:"status"`
	MainEvent   bool   `json:"main_event"`
	Hero        bool   `json:"hero"`
	ImageURL    string `json:"image_url"`
	Source      string `json:"source"`
	SourceURL   string `json:"source_url"`
	VideoKey    string `json:"video_key"`
	VideoURL    string `json:"video_url"`
	// Images is the ordered image list; a missing key (nil) keeps the current images.
	Images []string `json:"images"`
	// PublishAt (RFC 3339) schedules a draft; null or a missing key means not scheduled.
	PublishAt *time.Time `json:"publish_at"`
}

// ToInput maps the request body onto the service input.
func (r NewsRequest) ToInput() service.NewsInput {
	return service.NewsInput{
		Category:    models.Category(r.Category),
		Title:       r.Title,
		Description: r.Description,
		Text:        r.Text,
		Language:    r.Language,
		Status:      models.Status(r.Status),
		MainEvent:   r.MainEvent,
		Hero:        r.Hero,
		ImageURL:    r.ImageURL,
		Source:      r.Source,
		SourceURL:   r.SourceURL,
		VideoKey:    r.VideoKey,
		VideoURL:    r.VideoURL,
		Images:      r.Images,
		PublishAt:   r.PublishAt,
	}
}

// TranslationRequest is the body of a hand-edited translation.
type TranslationRequest struct {
	Title       string `json:"title" binding:"required"`
	Description string `json:"description"`
	Text        string `json:"text"`
}

// ToText maps the request body onto the translatable article text.
func (r TranslationRequest) ToText() models.TranslationText {
	return models.TranslationText{Title: r.Title, Description: r.Description, Text: r.Text}
}
