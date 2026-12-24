package site

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testBaseURL = "https://mandat.example"

func testArticle() *models.News {
	published := time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)

	return &models.News{
		Slug:            "kyiv-news",
		Title:           "Новина з Києва",
		Description:     "Короткий опис",
		MetaDescription: "SEO-опис",
		Language:        string(models.LangUA),
		Media:           models.Media{Cover: models.Photo{URL: "https://cdn.example.com/cover.webp"}},
		PublishedAt:     &published,
		UpdatedAt:       published.Add(time.Hour),
	}
}

func TestParseArticlePath(t *testing.T) {
	cases := []struct {
		path string
		lang models.Lang
		slug string
		ok   bool
	}{
		{"/news/kyiv-news", models.LangUA, "kyiv-news", true},
		{"/news/kyiv-news/", models.LangUA, "kyiv-news", true},
		{"/ru/news/kyiv-news", models.LangRU, "kyiv-news", true},
		{"/en/news/kyiv-news", models.LangEN, "kyiv-news", true},
		{"/ua/news/kyiv-news", "", "", false},
		{"/de/news/kyiv-news", "", "", false},
		{"/news", "", "", false},
		{"/news/", "", "", false},
		{"/news/a/b", "", "", false},
		{"/politics", "", "", false},
		{"/", "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			lang, slug, ok := ParseArticlePath(tc.path)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.lang, lang)
			assert.Equal(t, tc.slug, slug)
		})
	}
}

func TestArticlePath(t *testing.T) {
	assert.Equal(t, "/news/kyiv-news", ArticlePath(models.LangUA, "kyiv-news"))
	assert.Equal(t, "/ru/news/kyiv-news", ArticlePath(models.LangRU, "kyiv-news"))
	assert.Equal(t, "/en/news/a%20b", ArticlePath(models.LangEN, "a b"))
}

func TestArticleMeta_FullPage(t *testing.T) {
	news := testArticle()
	langs := []models.Lang{models.LangUA, models.LangRU, models.LangEN}

	meta := ArticleMeta(testBaseURL, news, langs)

	assert.Equal(t, "Новина з Києва — МАНДАТ", meta.Title)
	assert.Equal(t, "Новина з Києва", meta.Headline)
	assert.Equal(t, "SEO-опис", meta.Description)
	assert.Equal(t, "https://cdn.example.com/cover.webp", meta.Image)
	assert.Equal(t, TypeArticle, meta.Type)
	assert.Equal(t, "uk", meta.Lang)
	assert.Equal(t, "uk_UA", meta.Locale)
	assert.Equal(t, testBaseURL+"/news/kyiv-news", meta.URL)
	assert.Equal(t, news.PublishedAt, meta.PublishedTime)
	assert.Equal(t, news.UpdatedAt, *meta.ModifiedTime)
	assert.Equal(t, []Alternate{
		{HrefLang: "uk", URL: testBaseURL + "/news/kyiv-news"},
		{HrefLang: "ru", URL: testBaseURL + "/ru/news/kyiv-news"},
		{HrefLang: "en", URL: testBaseURL + "/en/news/kyiv-news"},
		{HrefLang: "x-default", URL: testBaseURL + "/news/kyiv-news"},
	}, meta.Alternates)
	assert.False(t, meta.NoIndex)
}

func TestArticleMeta_TranslatedTextUsesItsLanguage(t *testing.T) {
	news := testArticle()
	news.Language = string(models.LangEN)

	meta := ArticleMeta(testBaseURL, news, []models.Lang{models.LangUA, models.LangEN})

	assert.Equal(t, "en", meta.Lang)
	assert.Equal(t, "en_GB", meta.Locale)
	assert.Equal(t, testBaseURL+"/en/news/kyiv-news", meta.URL)
	assert.Len(t, meta.Alternates, 3)
}

func TestArticleMeta_FallsBackToShortDescription(t *testing.T) {
	news := testArticle()
	news.MetaDescription = "   "

	assert.Equal(t, "Короткий опис", ArticleMeta(testBaseURL, news, nil).Description)
}

func TestArticleMeta_SingleLanguageHasNoAlternates(t *testing.T) {
	meta := ArticleMeta(testBaseURL, testArticle(), []models.Lang{models.LangUA})

	assert.Empty(t, meta.Alternates)
}

func TestArticleMeta_XDefaultIsTheOriginalWithoutUkrainian(t *testing.T) {
	news := testArticle()
	news.Language = string(models.LangRU)

	meta := ArticleMeta(testBaseURL, news, []models.Lang{models.LangRU, models.LangEN})

	assert.Equal(t, Alternate{HrefLang: "x-default", URL: testBaseURL + "/ru/news/kyiv-news"},
		meta.Alternates[len(meta.Alternates)-1])
}

func TestArticleMeta_WithoutBaseURLSkipsAbsoluteTags(t *testing.T) {
	news := testArticle()
	news.Media.Cover.URL = "/media/cover.webp"

	meta := ArticleMeta("", news, []models.Lang{models.LangUA, models.LangRU})

	assert.Empty(t, meta.URL)
	assert.Empty(t, meta.Alternates)
	assert.Empty(t, meta.Image, "a relative image needs the base URL")
	assert.Equal(t, "Новина з Києва — МАНДАТ", meta.Title)
}

func TestArticleMeta_RelativeImageGetsTheBaseURL(t *testing.T) {
	news := testArticle()
	news.Media.Cover.URL = "/media/cover.webp"

	assert.Equal(t, testBaseURL+"/media/cover.webp", ArticleMeta(testBaseURL, news, nil).Image)
}

func TestArticleMeta_CustomTabTitleReplacesTitleTagOnly(t *testing.T) {
	news := testArticle()
	news.TabTitle = "  Своя вкладка  "

	meta := ArticleMeta(testBaseURL, news, []models.Lang{models.LangUA})

	assert.Equal(t, "Своя вкладка", meta.Title,
		"a non-empty tab_title replaces the whole <title>, without the site name")
	assert.Equal(t, news.Title, meta.Headline, "og:title stays the article headline")
}

func TestArticleMeta_EmptyTabTitleFallsBackToHeadlineAndSiteName(t *testing.T) {
	for _, value := range []string{"", "   "} {
		news := testArticle()
		news.TabTitle = value

		meta := ArticleMeta(testBaseURL, news, nil)

		assert.Equal(t, "Новина з Києва — МАНДАТ", meta.Title)
		assert.Equal(t, "Новина з Києва", meta.Headline)
	}
}

func TestArticleMeta_EmptyTabTitleUsesTheLocalizedHeadline(t *testing.T) {
	news := testArticle()
	news.Title = "English headline"
	news.Language = string(models.LangEN)
	news.TabTitle = ""

	meta := ArticleMeta(testBaseURL, news, []models.Lang{models.LangUA, models.LangEN})

	assert.Equal(t, "English headline — МАНДАТ", meta.Title)
	assert.Equal(t, "English headline", meta.Headline)
}

func TestNotFoundMeta(t *testing.T) {
	meta := NotFoundMeta("МАНДАТ — новини")

	assert.Equal(t, "МАНДАТ — новини", meta.Title)
	assert.True(t, meta.NoIndex)
}

func parseJSONLD(t *testing.T, raw string) map[string]any {
	t.Helper()
	require.NotEmpty(t, raw, "ArticleMeta must fill JSONLD")

	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &data))

	return data
}

func TestArticleMeta_JSONLDNewsArticle(t *testing.T) {
	news := testArticle()
	langs := []models.Lang{models.LangUA, models.LangRU, models.LangEN}

	data := parseJSONLD(t, ArticleMeta(testBaseURL, news, langs).JSONLD)

	assert.Equal(t, "https://schema.org", data["@context"])
	assert.Equal(t, "NewsArticle", data["@type"])
	assert.Equal(t, news.Title, data["headline"])
	assert.Equal(t, "SEO-опис", data["description"])
	assert.Equal(t, news.Media.Cover.URL, data["image"])
	assert.Equal(t, "2026-12-10T09:30:00Z", data["datePublished"])
	assert.Equal(t, "2026-12-10T10:30:00Z", data["dateModified"])
	assert.Equal(t, map[string]any{"@type": "Organization", "name": SiteName}, data["author"])
	assert.Equal(t, "uk", data["inLanguage"])
	assert.Equal(t, testBaseURL+"/news/kyiv-news", data["url"])
}

func TestArticleMeta_JSONLDAuthorIsThePersonWhenSet(t *testing.T) {
	news := testArticle()
	news.Author = "Олена Петренко"

	data := parseJSONLD(t, ArticleMeta(testBaseURL, news, nil).JSONLD)

	assert.Equal(t, map[string]any{"@type": "Person", "name": "Олена Петренко"}, data["author"])
}

func TestArticleMeta_JSONLDOmitsOptionalFields(t *testing.T) {
	news := testArticle()
	news.Media.Cover.URL = ""
	news.UpdatedAt = time.Time{}

	data := parseJSONLD(t, ArticleMeta("", news, nil).JSONLD)

	assert.NotContains(t, data, "image")
	assert.NotContains(t, data, "dateModified")
	assert.NotContains(t, data, "url")
	assert.Equal(t, "2026-12-10T09:30:00Z", data["datePublished"])
	assert.Equal(t, "uk", data["inLanguage"])
}

func TestArticleMeta_JSONLDUsesLocalizedLanguageAndURL(t *testing.T) {
	news := testArticle()
	news.Language = string(models.LangEN)

	data := parseJSONLD(t, ArticleMeta(testBaseURL, news, []models.Lang{models.LangUA, models.LangEN}).JSONLD)

	assert.Equal(t, "en", data["inLanguage"])
	assert.Equal(t, testBaseURL+"/en/news/kyiv-news", data["url"])
}

func TestArticleMeta_JSONLDEscapesMarkup(t *testing.T) {
	news := testArticle()
	news.Title = `Новина </script><script>alert(1)</script>`

	data := parseJSONLD(t, ArticleMeta(testBaseURL, news, nil).JSONLD)

	assert.Equal(t, news.Title, data["headline"])
}

func TestArticleMeta_BodyHasNoMarkers(t *testing.T) {
	article := testArticle()
	article.Text = `<figure data-photo="1"></figure><p>Перший</p>` +
		`<figure data-photo="2"></figure><figure data-telegram="mandat_ua/1969"></figure>` +
		`<p>Другий</p><figure data-photo="3"></figure>`

	body := ArticleMeta(testBaseURL, article, []models.Lang{models.LangUA}).Body

	assert.NotContains(t, body, "<figure")
	assert.Contains(t, body, "<p>Перший</p><p>Другий</p>")
}
