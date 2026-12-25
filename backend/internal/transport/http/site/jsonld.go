package site

import (
	"encoding/json"
	"time"

	"github.com/maxaixs/mandat/backend/internal/models"
)

type newsArticleLD struct {
	Context       string   `json:"@context"`
	Type          string   `json:"@type"`
	Headline      string   `json:"headline"`
	Description   string   `json:"description,omitempty"`
	Image         string   `json:"image,omitempty"`
	DatePublished string   `json:"datePublished,omitempty"`
	DateModified  string   `json:"dateModified,omitempty"`
	Author        authorLD `json:"author"`
	InLanguage    string   `json:"inLanguage,omitempty"`
	URL           string   `json:"url,omitempty"`
}

// authorLD is the person who wrote the article, or the newsroom as an organization.
type authorLD struct {
	Type string `json:"@type"`
	Name string `json:"name"`
}

// webSiteLD names the site, so that search results show it instead of the domain.
type webSiteLD struct {
	Context string `json:"@context"`
	Type    string `json:"@type"`
	Name    string `json:"name"`
	URL     string `json:"url"`
}

// webSiteJSON builds the schema.org WebSite JSON-LD for the home page at url.
func webSiteJSON(url string) string {
	raw, err := json.Marshal(webSiteLD{Context: "https://schema.org", Type: "WebSite", Name: SiteName, URL: url})
	if err != nil {
		return ""
	}

	return string(raw)
}

// newsArticleJSON builds the schema.org NewsArticle JSON-LD for an article page.
func newsArticleJSON(news *models.News, meta Meta) string {
	ld := newsArticleLD{
		Context:     "https://schema.org",
		Type:        "NewsArticle",
		Headline:    meta.Headline,
		Description: meta.Description,
		Image:       meta.Image,
		Author:      authorLD{Type: "Organization", Name: SiteName},
		InLanguage:  meta.Lang,
		URL:         meta.URL,
	}
	if news.Author != "" {
		ld.Author = authorLD{Type: "Person", Name: news.Author}
	}
	if news.PublishedAt != nil && !news.PublishedAt.IsZero() {
		ld.DatePublished = news.PublishedAt.UTC().Format(time.RFC3339)
	}
	if !news.UpdatedAt.IsZero() {
		ld.DateModified = news.UpdatedAt.UTC().Format(time.RFC3339)
	}

	raw, err := json.Marshal(ld)
	if err != nil {
		return ""
	}

	return string(raw)
}
