package site

import (
	"encoding/xml"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/maxaixs/mandat/backend/internal/models"
)

type newsURLSet struct {
	URLs []struct {
		Loc  string `xml:"loc"`
		News struct {
			Publication struct {
				Name     string `xml:"name"`
				Language string `xml:"language"`
			} `xml:"publication"`
			Date  string `xml:"publication_date"`
			Title string `xml:"title"`
		} `xml:"news"`
	} `xml:"url"`
}

func TestSitemap_ArticlesCarryLastmod(t *testing.T) {
	updated := time.Date(2026, 12, 22, 16, 30, 0, 0, time.FixedZone("Kyiv", 2*60*60))

	body := string(Sitemap(testBaseURL, []models.SitemapArticle{
		{Slug: "kyiv-news", Langs: []models.Lang{models.LangUA}, UpdatedAt: updated},
	}))

	assert.Contains(t, body,
		"<loc>"+testBaseURL+"/news/kyiv-news</loc><lastmod>2026-12-22T14:30:00Z</lastmod>")
	assert.Contains(t, body, "<loc>"+testBaseURL+"/about</loc></url>", "static pages have no date")
}

func TestNewsSitemap_ListsOnlyTheLastTwoDaysInEachLanguage(t *testing.T) {
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	fresh := now.Add(-time.Hour)
	old := now.Add(-49 * time.Hour)
	future := now.Add(time.Hour)

	entries := []models.SitemapArticle{
		{
			Slug:        "kyiv-news",
			Langs:       []models.Lang{models.LangUA, models.LangEN},
			Titles:      map[models.Lang]string{models.LangUA: "Київ & <область>", models.LangEN: "Kyiv"},
			PublishedAt: &fresh,
		},
		{Slug: "old", Langs: []models.Lang{models.LangUA}, PublishedAt: &old,
			Titles: map[models.Lang]string{models.LangUA: "Стара"}},
		{Slug: "future", Langs: []models.Lang{models.LangUA}, PublishedAt: &future,
			Titles: map[models.Lang]string{models.LangUA: "Майбутня"}},
		{Slug: "undated", Langs: []models.Lang{models.LangUA},
			Titles: map[models.Lang]string{models.LangUA: "Без дати"}},
	}

	var set newsURLSet
	require.NoError(t, xml.Unmarshal(NewsSitemap(testBaseURL, entries, now), &set))

	require.Len(t, set.URLs, 2)
	assert.Equal(t, testBaseURL+"/news/kyiv-news", set.URLs[0].Loc)
	assert.Equal(t, "МАНДАТ", set.URLs[0].News.Publication.Name)
	assert.Equal(t, "uk", set.URLs[0].News.Publication.Language)
	assert.Equal(t, "2026-12-22T17:00:00Z", set.URLs[0].News.Date)
	assert.Equal(t, "Київ & <область>", set.URLs[0].News.Title)
	assert.Equal(t, testBaseURL+"/en/news/kyiv-news", set.URLs[1].Loc)
	assert.Equal(t, "en", set.URLs[1].News.Publication.Language)
}

func TestNewsSitemap_IsLimitedToAThousandURLs(t *testing.T) {
	now := time.Date(2026, 12, 22, 18, 0, 0, 0, time.UTC)
	entries := make([]models.SitemapArticle, 1001)
	for i := range entries {
		entries[i] = models.SitemapArticle{
			Slug: fmt.Sprintf("n-%d", i), Langs: []models.Lang{models.LangUA},
			Titles: map[models.Lang]string{models.LangUA: "Заголовок"}, PublishedAt: &now,
		}
	}

	var set newsURLSet
	require.NoError(t, xml.Unmarshal(NewsSitemap(testBaseURL, entries, now), &set))

	assert.Len(t, set.URLs, 1000)
}

func TestRobots_ListsTheNewsSitemap(t *testing.T) {
	assert.Contains(t, string(Robots(testBaseURL)), "Sitemap: "+testBaseURL+"/news-sitemap.xml")
}

func TestShell_ArticleTextIsInTheHTMLAndEscaped(t *testing.T) {
	shell, err := LoadShell(writeIndex(t, testIndex))
	require.NoError(t, err)

	news := &models.News{
		Slug: "kyiv-news", Title: "Новина <1>", Language: string(models.LangUA),
		Text: "Перший абзац.\r\n\r\n  <script>alert(1)</script>\nТретій.",
	}
	page := string(shell.Render(ArticleMeta(testBaseURL, news, []models.Lang{models.LangUA})))

	assert.Contains(t, page, `<div id="root"><article`)
	assert.Contains(t, page, "<h1>Новина &lt;1&gt;</h1>")
	assert.Contains(t, page, "<p>Перший абзац.</p>")
	assert.Contains(t, page, "<p>&lt;script&gt;alert(1)&lt;/script&gt;</p>")
	assert.Contains(t, page, "<p>Третій.</p></article></div>")
	assert.NotContains(t, page, "<p></p>")
}

func TestShell_OtherPagesKeepAnEmptyRoot(t *testing.T) {
	shell, err := LoadShell(writeIndex(t, testIndex))
	require.NoError(t, err)

	meta, ok := PageMeta(testBaseURL, models.LangUA, "about")
	require.True(t, ok)

	assert.Contains(t, string(shell.Render(meta)), `<div id="root"></div>`)
}
