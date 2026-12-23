// Package models contains the domain types of the news platform.
package models

import (
	"time"

	"github.com/google/uuid"
)

// Status is the publication state of a news article.
type Status string

const (
	StatusDraft     Status = "draft"
	StatusPublished Status = "published"
)

// Valid reports whether s is a known status.
func (s Status) Valid() bool {
	return s == StatusDraft || s == StatusPublished
}

// TextFormat tells how a news text is stored.
type TextFormat string

const (
	// TextFormatPlain is legacy plain text with newlines.
	TextFormatPlain TextFormat = "plain"
	// TextFormatHTML is sanitized HTML using the rich-text allowlist.
	TextFormatHTML TextFormat = "html"
)

// Valid reports whether f is a known text format.
func (f TextFormat) Valid() bool {
	return f == TextFormatPlain || f == TextFormatHTML
}

// Category is a content rubric; values must match the frontend union type.
type Category string

const (
	CategoryAnalytics Category = "Міжнародні новини"
	CategoryInsides   Category = "Спорт"
	CategoryImportant Category = "Інтерв'ю"
	CategoryEconomics Category = "Економіка"
	CategoryPolitics  Category = "Політика"
	CategoryRegional  Category = "Регіональні новини"
)

// Valid reports whether c is one of the fixed rubrics.
func (c Category) Valid() bool {
	switch c {
	case CategoryAnalytics, CategoryInsides,
		CategoryImportant, CategoryEconomics,
		CategoryPolitics, CategoryRegional:
		return true
	}
	return false
}

// VideoKind tells how an article video is delivered.
type VideoKind string

const (
	// VideoKindFile is a file stored in our object storage.
	VideoKindFile VideoKind = "file"
	// VideoKindEmbed is a canonical YouTube or Vimeo player URL.
	VideoKindEmbed VideoKind = "embed"
)

// Valid reports whether k is a known video kind.
func (k VideoKind) Valid() bool {
	return k == VideoKindFile || k == VideoKindEmbed
}

// Video is the single video attached to an article.
type Video struct {
	Kind VideoKind
	URL  string
}

// News is a news article. Views and timestamps are system-owned:
// clients never set them through the API.
type News struct {
	ID       uuid.UUID
	Slug     string
	Category Category
	Title    string
	// TabTitle is the optional browser tab title; empty falls back to Title + site name.
	TabTitle    string
	Description string
	Text        string
	// TextFormat describes Text; repository reads always return HTML.
	TextFormat TextFormat
	// MetaDescription is the optional SEO description; the page falls back to Description.
	MetaDescription string
	// Tags are shown at the end of the article and searchable; never nil after a read.
	Tags      []string
	Language  string
	Status    Status
	Views     int64
	MainEvent bool
	// Hero marks the site-wide «Головна подія» shown in the home-page hero.
	Hero     bool
	CoverURL string
	// CoverCaption and CoverAuthor describe the cover; both are optional.
	CoverCaption string
	CoverAuthor  string
	Source       string
	SourceURL    string
	// Video is nil when the article has no video.
	Video *Video
	// VideoCaption is the optional text under the video; empty without a video.
	VideoCaption string
	// ImageURLs are the extra images in display order; empty means none.
	ImageURLs []string
	// ImageCaptions and ImageAuthors are aligned with ImageURLs; entries may be empty.
	ImageCaptions []string
	ImageAuthors  []string
	// PublishAt is when a scheduled draft goes live; nil when it is not scheduled.
	PublishAt   *time.Time
	PublishedAt *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
	// Translations holds the non-original languages; filled only for the admin panel.
	Translations map[Lang]*Translation
}

// ArchiveKind tells where an archive photo comes from.
type ArchiveKind string

// Archive photo kinds.
const (
	ArchiveKindCover ArchiveKind = "cover"
	ArchiveKindImage ArchiveKind = "image"
	// ArchiveKindUpload is a photo added to the archive itself.
	ArchiveKindUpload ArchiveKind = "upload"
)

// ArchiveImage is one photo kept in the storage, with the article that uses it. A photo added to
// the archive itself has no article, and NewsCreatedAt is the time it was added.
type ArchiveImage struct {
	URL           string
	Kind          ArchiveKind
	Caption       string
	Author        string
	NewsSlug      string
	NewsTitle     string
	NewsCreatedAt time.Time
}

// SEODuplicates reports which SEO texts of an article another article already uses.
type SEODuplicates struct {
	Title           bool
	MetaDescription bool
	// Slug reports a requested link that another article uses now or used before.
	Slug bool
}

// SitemapArticle is what the sitemaps need of a published article.
type SitemapArticle struct {
	Slug  string
	Langs []Lang
	// Titles holds the headline in each of Langs.
	Titles      map[Lang]string
	PublishedAt *time.Time
	// UpdatedAt is the latest change of the article or of a done translation.
	UpdatedAt time.Time
}

// ListFilter selects a window of news: up to Limit rows after skipping Offset.
// Nil Status and Category mean all statuses and categories. A non-empty Lang returns
// the texts in that language, falling back to the original where no translation is done.
type ListFilter struct {
	Status   *Status
	Category *Category
	Lang     Lang
	Limit    int
	Offset   int
}
