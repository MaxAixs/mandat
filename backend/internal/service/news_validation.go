package service

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/richtext"
)

// Limits of the SEO description, tags, photo credits and the article author, counted in characters.
// A draft may keep an SEO description up to MaxMetaDescriptionLen; publishing needs one of at
// most MaxPublishedMetaDescriptionLen.
const (
	MaxMetaDescriptionLen          = 300
	MaxPublishedMetaDescriptionLen = 160
	MaxTabTitleLen                 = 120
	MaxTags                        = 10
	MaxTagLen                      = 40
	MaxCaptionLen                  = 300
	MaxAuthorLen                   = 100
)

// validateNews normalizes the input in place and checks the editable article fields.
func validateNews(input *NewsInput) error {
	input.Title = strings.TrimSpace(input.Title)
	if input.Title == "" {
		return errs.NewValidationError("title", "title is required")
	}

	input.TabTitle = strings.TrimSpace(input.TabTitle)
	if utf8.RuneCountInString(input.TabTitle) > MaxTabTitleLen {
		return errs.NewValidationError("tab_title",
			fmt.Sprintf("tab title must be at most %d characters", MaxTabTitleLen))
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
	input.Text = richtext.SanitizeHTML(input.Text)
	if (status == models.StatusPublished || input.PublishAt != nil) && richtext.VisibleText(input.Text) == "" {
		return errs.NewValidationError("text", "text is required for published articles")
	}

	input.Source = strings.TrimSpace(input.Source)
	input.SourceURL = strings.TrimSpace(input.SourceURL)
	if input.SourceURL != "" && input.Source == "" {
		return errs.NewValidationError("source", "source is required when source_url is set")
	}
	input.Author = strings.TrimSpace(input.Author)
	if utf8.RuneCountInString(input.Author) > MaxAuthorLen {
		return errs.NewValidationError("author", fmt.Sprintf("author must be at most %d characters", MaxAuthorLen))
	}

	if !models.Lang(input.Language).Valid() {
		return errs.NewValidationError("language", fmt.Sprintf("unknown language %q", input.Language))
	}

	input.MetaDescription = strings.TrimSpace(input.MetaDescription)
	metaLen := utf8.RuneCountInString(input.MetaDescription)
	if metaLen > MaxMetaDescriptionLen {
		return errs.NewValidationError("meta_description",
			fmt.Sprintf("meta description must be at most %d characters", MaxMetaDescriptionLen))
	}
	if publishing(*input) && metaLen == 0 {
		return errs.NewValidationError("meta_description", "an SEO description is required for publishing")
	}
	if publishing(*input) && metaLen > MaxPublishedMetaDescriptionLen {
		return errs.NewValidationError("meta_description",
			fmt.Sprintf("a published SEO description must be at most %d characters", MaxPublishedMetaDescriptionLen))
	}

	tags, err := normalizeTags(input.Tags)
	if err != nil {
		return err
	}
	input.Tags = tags

	input.CoverCaption = strings.TrimSpace(input.CoverCaption)
	if utf8.RuneCountInString(input.CoverCaption) > MaxCaptionLen {
		return errs.NewValidationError("cover_caption", fmt.Sprintf("caption must be at most %d characters", MaxCaptionLen))
	}
	input.CoverAuthor = strings.TrimSpace(input.CoverAuthor)
	if utf8.RuneCountInString(input.CoverAuthor) > MaxAuthorLen {
		return errs.NewValidationError("cover_author", fmt.Sprintf("author must be at most %d characters", MaxAuthorLen))
	}

	// A caption belongs to a video: a save without one drops it.
	if strings.TrimSpace(input.VideoKey) == "" && strings.TrimSpace(input.VideoURL) == "" {
		input.VideoCaption = ""
	}
	input.VideoCaption = richtext.VisibleText(input.VideoCaption)
	if utf8.RuneCountInString(input.VideoCaption) > MaxCaptionLen {
		return errs.NewValidationError("video_caption", fmt.Sprintf("caption must be at most %d characters", MaxCaptionLen))
	}

	for i := range input.Images {
		image := &input.Images[i]
		image.URL = strings.TrimSpace(image.URL)
		image.Caption = strings.TrimSpace(image.Caption)
		image.Author = strings.TrimSpace(image.Author)
		if utf8.RuneCountInString(image.Caption) > MaxCaptionLen {
			return errs.NewValidationError("images", fmt.Sprintf("a caption must be at most %d characters", MaxCaptionLen))
		}
		if utf8.RuneCountInString(image.Author) > MaxAuthorLen {
			return errs.NewValidationError("images", fmt.Sprintf("an author must be at most %d characters", MaxAuthorLen))
		}
	}

	return nil
}

// publishing reports a save that makes the article public now or schedules it.
func publishing(input NewsInput) bool {
	return input.Status == models.StatusPublished || input.PublishAt != nil
}

// validateTranslation normalizes a hand-edited translation in place: the same limits as the
// original, one caption for each of the article's imageCount images, and a video caption only
// when the article has a video. Photos are placed as in the original, so its own markers go.
func validateTranslation(text *models.TranslationText, imageCount int, hasVideo bool) error {
	text.Title = strings.TrimSpace(text.Title)
	text.Description = strings.TrimSpace(text.Description)
	text.Text = richtext.StripMarkers(richtext.SanitizeHTML(text.Text))
	if text.Title == "" {
		return errs.NewValidationError("title", "title is required")
	}

	text.TabTitle = strings.TrimSpace(text.TabTitle)
	if utf8.RuneCountInString(text.TabTitle) > MaxTabTitleLen {
		return errs.NewValidationError("tab_title",
			fmt.Sprintf("tab title must be at most %d characters", MaxTabTitleLen))
	}

	text.MetaDescription = strings.TrimSpace(text.MetaDescription)
	if utf8.RuneCountInString(text.MetaDescription) > MaxMetaDescriptionLen {
		return errs.NewValidationError("meta_description",
			fmt.Sprintf("meta description must be at most %d characters", MaxMetaDescriptionLen))
	}

	tags, err := normalizeTags(text.Tags)
	if err != nil {
		return err
	}
	text.Tags = tags

	text.CoverCaption = strings.TrimSpace(text.CoverCaption)
	if utf8.RuneCountInString(text.CoverCaption) > MaxCaptionLen {
		return errs.NewValidationError("cover_caption", fmt.Sprintf("caption must be at most %d characters", MaxCaptionLen))
	}

	if !hasVideo {
		text.VideoCaption = ""
	}
	text.VideoCaption = richtext.VisibleText(text.VideoCaption)
	if utf8.RuneCountInString(text.VideoCaption) > MaxCaptionLen {
		return errs.NewValidationError("video_caption", fmt.Sprintf("caption must be at most %d characters", MaxCaptionLen))
	}

	if len(text.ImageCaptions) != imageCount {
		return errs.NewValidationError("image_captions",
			fmt.Sprintf("expected %d image captions, got %d", imageCount, len(text.ImageCaptions)))
	}
	captions := make([]string, 0, imageCount)
	for _, caption := range text.ImageCaptions {
		caption = strings.TrimSpace(caption)
		if utf8.RuneCountInString(caption) > MaxCaptionLen {
			return errs.NewValidationError("image_captions",
				fmt.Sprintf("a caption must be at most %d characters", MaxCaptionLen))
		}
		captions = append(captions, caption)
	}
	text.ImageCaptions = captions

	return nil
}

// normalizeTags trims the tags and drops empty ones and repeats that differ only in case,
// keeping the first spelling; the result is never nil.
func normalizeTags(raw []string) ([]string, error) {
	tags := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, tag := range raw {
		tag = strings.TrimSpace(tag)
		key := strings.ToLower(tag)
		if tag == "" || seen[key] {
			continue
		}
		if strings.ContainsAny(tag, "#,") {
			return nil, errs.NewValidationError("tags", "a tag cannot contain # or a comma")
		}
		if utf8.RuneCountInString(tag) > MaxTagLen {
			return nil, errs.NewValidationError("tags", fmt.Sprintf("a tag must be at most %d characters", MaxTagLen))
		}
		seen[key] = true
		tags = append(tags, tag)
	}
	if len(tags) > MaxTags {
		return nil, errs.NewValidationError("tags", fmt.Sprintf("at most %d tags are allowed", MaxTags))
	}

	return tags, nil
}
