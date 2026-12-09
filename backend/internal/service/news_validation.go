package service

import (
	"fmt"
	"strings"
	"time"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
)

// validateNews normalizes the input in place and checks the editable article fields.
func validateNews(input *NewsInput) error {
	input.Title = strings.TrimSpace(input.Title)
	if input.Title == "" {
		return errs.NewValidationError("title", "title is required")
	}

	if input.Category == "" {
		return errs.NewValidationError("category", "category is required")
	}
	if !input.Category.Valid() {
		return errs.NewValidationError("category", fmt.Sprintf("unknown category %q", input.Category))
	}

	status := models.StatusDraft
	if input.Status != "" {
		status = input.Status
		if !status.Valid() {
			return errs.NewValidationError("status", fmt.Sprintf("unknown status %q", input.Status))
		}
	}
	if input.PublishAt != nil && status != models.StatusDraft {
		return errs.NewValidationError("publish_at", "only a draft can be scheduled")
	}
	if input.PublishAt != nil && !input.PublishAt.After(time.Now()) {
		return errs.NewValidationError("publish_at", "publish_at must be in the future")
	}
	if (status == models.StatusPublished || input.PublishAt != nil) && strings.TrimSpace(input.Text) == "" {
		return errs.NewValidationError("text", "text is required for published articles")
	}

	input.Source = strings.TrimSpace(input.Source)
	input.SourceURL = strings.TrimSpace(input.SourceURL)
	if input.SourceURL != "" && input.Source == "" {
		return errs.NewValidationError("source", "source is required when source_url is set")
	}

	if !models.Lang(input.Language).Valid() {
		return errs.NewValidationError("language", fmt.Sprintf("unknown language %q", input.Language))
	}

	if slugify(input.Title) == "" {
		return errs.NewValidationError("title", "cannot derive a slug from the title")
	}

	return nil
}
