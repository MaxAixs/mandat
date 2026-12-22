package site

import (
	"encoding/xml"
	"net/url"
	"strings"
	"testing"

	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sitemapURLSet struct {
	XMLName xml.Name `xml:"urlset"`
	XMLNS   string   `xml:"xmlns,attr"`
	URLs    []struct {
		Loc string `xml:"loc"`
	} `xml:"url"`
}

func parseSitemap(t *testing.T, raw []byte) []string {
	t.Helper()

	var set sitemapURLSet
	require.NoError(t, xml.Unmarshal(raw, &set))
	assert.Equal(t, "http://www.sitemaps.org/schemas/sitemap/0.9", set.XMLNS)

	locs := make([]string, 0, len(set.URLs))
	for _, entry := range set.URLs {
		locs = append(locs, entry.Loc)
	}

	return locs
}

func TestParseLangPath(t *testing.T) {
	cases := []struct {
		path  string
		lang  models.Lang
		route string
		ok    bool
	}{
		{"", models.LangUA, "", true},
		{"/", models.LangUA, "", true},
		{"/about", models.LangUA, "about", true},
		{"/about/", models.LangUA, "about", true},
		{"/admin/login", models.LangUA, "admin/login", true},
		{"/news/kyiv-news", models.LangUA, "news/kyiv-news", true},
		{"/ru", models.LangRU, "", true},
		{"/ru/", models.LangRU, "", true},
		{"/ru/about", models.LangRU, "about", true},
		{"/ru/about/", models.LangRU, "about", true},
		{"/ru/advertising/banners", models.LangRU, "advertising/banners", true},
		{"/en", models.LangEN, "", true},
		{"/en/about", models.LangEN, "about", true},
		{"/en/admin/login", models.LangEN, "admin/login", true},
		{"/ua/about", models.LangUA, "ua/about", true},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			lang, route, ok := ParseLangPath(tc.path)
			assert.Equal(t, tc.ok, ok)
			assert.Equal(t, tc.lang, lang)
			assert.Equal(t, tc.route, route)
		})
	}
}

func TestPageMeta_PublicRoutes(t *testing.T) {
	routes := []string{
		"", "economics", "sport", "international", "politics", "regional", "interview",
		"news", "rules", "advertising", "advertising/banners", "advertising/longreads",
		"advertising/partner-materials", "advertising/client-projects",
		"contacts", "search", "about", "editorial-policy",
	}
	langs := []struct {
		lang   models.Lang
		prefix string
		html   string
		locale string
	}{
		{models.LangUA, "", "uk", "uk_UA"},
		{models.LangRU, "/ru", "ru", "ru_RU"},
		{models.LangEN, "/en", "en", "en_GB"},
	}

	for _, l := range langs {
		for _, route := range routes {
			t.Run(string(l.lang)+"/"+route, func(t *testing.T) {
				meta, ok := PageMeta(testBaseURL, l.lang, route)
				require.True(t, ok)
				assert.NotEmpty(t, meta.Title)
				assert.NotEmpty(t, meta.Description)
				assert.Equal(t, TypeWebsite, meta.Type)
				assert.Equal(t, l.html, meta.Lang)
				assert.Equal(t, l.locale, meta.Locale)
				assert.False(t, meta.NoIndex)

				wantURL := testBaseURL + l.prefix
				if route != "" {
					wantURL += "/" + route
				}
				assert.Equal(t, wantURL, strings.TrimRight(meta.URL, "/"))
			})
		}
	}
}

func TestPageMeta_TitlesAreRouteSpecific(t *testing.T) {
	home, ok := PageMeta(testBaseURL, models.LangUA, "")
	require.True(t, ok)
	about, ok := PageMeta(testBaseURL, models.LangUA, "about")
	require.True(t, ok)
	contacts, ok := PageMeta(testBaseURL, models.LangUA, "contacts")
	require.True(t, ok)

	assert.NotEqual(t, home.Title, about.Title)
	assert.NotEqual(t, about.Title, contacts.Title)
}

func TestPageMeta_AdminPagesAreNoIndex(t *testing.T) {
	for _, route := range []string{"admin", "admin/login"} {
		meta, ok := PageMeta(testBaseURL, models.LangUA, route)
		require.True(t, ok, route)
		assert.True(t, meta.NoIndex, route)
		assert.Equal(t, TypeWebsite, meta.Type, route)
		assert.NotEmpty(t, meta.Title, route)
	}
}

func TestPageMeta_UnknownRoutesReturnFalse(t *testing.T) {
	for _, route := range []string{
		"mandat-404-test-dec22", "foo/bar", "ua/about",
		"news/kyiv-news", "about/extra",
	} {
		_, ok := PageMeta(testBaseURL, models.LangUA, route)
		assert.False(t, ok, route)
	}
}

func TestRobots(t *testing.T) {
	body := string(Robots(testBaseURL))

	assert.Contains(t, body, "User-agent: *")
	assert.Contains(t, body, "Allow: /")
	assert.Contains(t, body, "Sitemap: "+testBaseURL+"/sitemap.xml")
}

func TestSitemap_StaticPagesAndArticlesInEachLanguage(t *testing.T) {
	entries := []models.SitemapArticle{
		{Slug: "kyiv-news", Langs: []models.Lang{models.LangUA, models.LangRU}},
		{Slug: "english-only", Langs: []models.Lang{models.LangEN}},
	}

	locs := parseSitemap(t, Sitemap(testBaseURL, entries))

	normalized := make(map[string]bool, len(locs))
	for _, loc := range locs {
		parsed, err := url.Parse(loc)
		require.NoError(t, err)
		assert.Equal(t, "https", parsed.Scheme)
		assert.Equal(t, "mandat.example", parsed.Host)
		normalized[strings.TrimRight(loc, "/")] = true
	}
	assert.Len(t, normalized, len(locs), "sitemap must not repeat URLs")

	for _, want := range []string{
		testBaseURL,
		testBaseURL + "/ru",
		testBaseURL + "/en",
		testBaseURL + "/economics",
		testBaseURL + "/ru/economics",
		testBaseURL + "/en/economics",
		testBaseURL + "/news",
		testBaseURL + "/ru/news",
		testBaseURL + "/en/news",
		testBaseURL + "/about",
		testBaseURL + "/ru/about",
		testBaseURL + "/en/about",
		testBaseURL + "/editorial-policy",
		testBaseURL + "/en/editorial-policy",
		testBaseURL + "/advertising/banners",
		testBaseURL + "/en/advertising/banners",
		testBaseURL + "/news/kyiv-news",
		testBaseURL + "/ru/news/kyiv-news",
		testBaseURL + "/en/news/english-only",
	} {
		assert.True(t, normalized[want], "missing %s in sitemap", want)
	}

	for _, unwanted := range []string{
		testBaseURL + "/en/news/kyiv-news",
		testBaseURL + "/news/english-only",
		testBaseURL + "/admin",
		testBaseURL + "/admin/login",
	} {
		assert.False(t, normalized[unwanted], "unexpected %s in sitemap", unwanted)
	}
}

func TestSitemap_WithoutArticlesStillHasStaticPages(t *testing.T) {
	locs := parseSitemap(t, Sitemap(testBaseURL, nil))

	var normalized []string
	for _, loc := range locs {
		normalized = append(normalized, strings.TrimRight(loc, "/"))
	}
	assert.Contains(t, normalized, testBaseURL)
	assert.Contains(t, normalized, testBaseURL+"/ru/about")
	assert.Contains(t, normalized, testBaseURL+"/en/news")
	for _, loc := range locs {
		assert.NotContains(t, loc, "/news/", "no article URLs when no entries are provided: %s", loc)
	}
}
