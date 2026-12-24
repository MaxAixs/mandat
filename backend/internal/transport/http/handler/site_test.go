package handler_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/service"
	httptransport "github.com/maxaixs/mandat/backend/internal/transport/http"
	"github.com/maxaixs/mandat/backend/internal/transport/http/handler"
	"github.com/maxaixs/mandat/backend/internal/transport/http/site"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const siteBaseURL = "https://mandat.example"

// siteFileTime is the mod time of every built file; the fraction of a second is cut off in HTTP dates.
var siteFileTime = time.Date(2026, 12, 1, 10, 0, 0, 500_000_000, time.UTC)

const siteIndex = `<!doctype html>
<html lang="uk">
  <head>
    <script>document.documentElement.dataset.ready = '1'</script>
    <title>МАНДАТ — новини, інсайди, аналітика</title>
  </head>
  <body><div id="root"></div></body>
</html>
`

// fakeSitePages answers GetPublishedPage from a map of current slugs and old ones.
type fakeSitePages struct {
	pages          map[string]*service.PublishedPage
	oldSlugs       map[string]string
	err            error
	lastLang       string
	sitemapEntries []models.SitemapArticle
	sitemapErr     error
}

func (f *fakeSitePages) GetPublishedPage(_ context.Context, slug string, lang string) (*service.PublishedPage, error) {
	f.lastLang = lang
	if f.err != nil {
		return nil, f.err
	}
	if current, ok := f.oldSlugs[slug]; ok {
		slug = current
	}
	page, ok := f.pages[slug]
	if !ok {
		return nil, fmt.Errorf("fake: %w", errs.ErrNewsNotFound)
	}

	return page, nil
}

func (f *fakeSitePages) ListPublishedSitemap(_ context.Context) ([]models.SitemapArticle, error) {
	if f.sitemapErr != nil {
		return nil, f.sitemapErr
	}
	if f.sitemapEntries != nil {
		return f.sitemapEntries, nil
	}

	return []models.SitemapArticle{
		{Slug: "kyiv-news", Langs: []models.Lang{models.LangUA, models.LangEN}},
	}, nil
}

func setupSiteRouter(t *testing.T, pages *fakeSitePages) http.Handler {
	t.Helper()

	return setupSiteRouterWithBase(t, pages, siteBaseURL)
}

func setupSiteRouterWithBase(t *testing.T, pages *fakeSitePages, baseURL string) http.Handler {
	t.Helper()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, site.IndexFile), []byte(siteIndex), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "assets"), 0o755))
	for name, content := range map[string]string{
		"assets/index-abc.js":   "console.log(1)",
		"assets/index-abc.css":  "body{margin:0}",
		"assets/logo-abc.svg":   "<svg/>",
		"assets/font-abc.woff2": "wOF2",
		"favicon.svg":           "<svg/>",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
		require.NoError(t, os.Chtimes(filepath.Join(dir, name), siteFileTime, siteFileTime))
	}

	shell, err := site.LoadShell(dir)
	require.NoError(t, err)

	httpSrv, err := httptransport.New(
		httptransport.HTTPConfig{},
		nil,
		handler.NewHealthHandler(nil),
		handler.NewSiteHandler(pages, shell, dir, baseURL),
	)
	require.NoError(t, err)

	return httpSrv.Handler()
}

func sitePages() *fakeSitePages {
	published := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

	return &fakeSitePages{
		pages: map[string]*service.PublishedPage{
			"kyiv-news": {
				News: &models.News{
					Slug:            "kyiv-news",
					Title:           "Новина з Києва",
					Description:     "Короткий опис",
					MetaDescription: "SEO-опис новини",
					Language:        string(models.LangUA),
					Media:           models.Media{Cover: models.Photo{URL: "https://cdn.example.com/cover.webp"}},
					Status:          models.StatusPublished,
					PublishedAt:     &published,
					UpdatedAt:       published,
				},
				Langs: []models.Lang{models.LangUA, models.LangEN},
			},
		},
		oldSlugs: map[string]string{"old-kyiv": "kyiv-news"},
		sitemapEntries: []models.SitemapArticle{
			{Slug: "kyiv-news", Langs: []models.Lang{models.LangUA, models.LangEN}},
			{Slug: "regional-story", Langs: []models.Lang{models.LangUA, models.LangRU}},
		},
	}
}

func getSite(router http.Handler, method string, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	return rec
}

// getEncoded is getSite with an Accept-Encoding header; an empty value sends none.
func getEncoded(router http.Handler, method string, path string, acceptEncoding string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	return rec
}

func TestSite_ArticlePageCarriesPreviewTags(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	rec := getSite(router, http.MethodGet, "/news/kyiv-news")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
	assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "script-src 'self' https://*.googletagmanager.com 'sha256-")
	body := rec.Body.String()
	assert.Contains(t, body, "<title>Новина з Києва — МАНДАТ</title>")
	assert.Contains(t, body, `<meta property="og:title" content="Новина з Києва">`)
	assert.Contains(t, body, `<meta property="og:description" content="SEO-опис новини">`)
	assert.Contains(t, body, `<meta property="og:image" content="https://cdn.example.com/cover.webp">`)
	assert.Contains(t, body, `<link rel="canonical" href="https://mandat.example/news/kyiv-news">`)
	assert.Contains(t, body, `hreflang="en" href="https://mandat.example/en/news/kyiv-news"`)
	assert.Contains(t, body, `<div id="root"><article`, "the article text is in the HTML")
	assert.Contains(t, body, "<h1>Новина з Києва</h1>")
}

func TestSite_ArticlePageUsesCustomTabTitleInTitleTag(t *testing.T) {
	pages := sitePages()
	pages.pages["kyiv-news"].News.TabTitle = "  Вкладка про Київ  "
	router := setupSiteRouter(t, pages)

	rec := getSite(router, http.MethodGet, "/news/kyiv-news")

	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, "<title>Вкладка про Київ</title>")
	assert.NotContains(t, body, "<title>Новина з Києва — МАНДАТ</title>")
	assert.Contains(t, body, `<meta property="og:title" content="Новина з Києва">`)
}

func TestSite_ArticlePageEscapesCustomTabTitle(t *testing.T) {
	pages := sitePages()
	pages.pages["kyiv-news"].News.TabTitle = `  Вкладка "тест" <b>&</b>  `
	router := setupSiteRouter(t, pages)

	rec := getSite(router, http.MethodGet, "/news/kyiv-news")

	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	assert.Contains(t, body, `<title>Вкладка &#34;тест&#34; &lt;b&gt;&amp;&lt;/b&gt;</title>`)
	assert.Contains(t, body, `<meta property="og:title" content="Новина з Києва">`,
		"og:title stays the headline even when the custom tab title has markup")
}

func TestSite_LocalizedArticleAsksForItsLanguage(t *testing.T) {
	pages := sitePages()
	router := setupSiteRouter(t, pages)

	rec := getSite(router, http.MethodGet, "/en/news/kyiv-news")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "en", pages.lastLang)
}

func TestSite_OldSlugRedirectsPermanently(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	rec := getSite(router, http.MethodGet, "/en/news/old-kyiv")

	assert.Equal(t, http.StatusMovedPermanently, rec.Code)
	assert.Equal(t, "/en/news/kyiv-news", rec.Header().Get("Location"))
}

func TestSite_MissingArticleIsNotFoundAndNotIndexed(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	rec := getSite(router, http.MethodGet, "/news/missing")

	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Contains(t, rec.Body.String(), `<meta name="robots" content="noindex">`)
	assert.Contains(t, rec.Body.String(), `<div id="root"></div>`, "the SPA still renders its own page")
}

func TestSite_ServiceFailureReturns503WithNoIndex(t *testing.T) {
	pages := sitePages()
	pages.err = errors.New("db down")
	router := setupSiteRouter(t, pages)

	rec := getSite(router, http.MethodGet, "/news/kyiv-news")

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Contains(t, rec.Body.String(), `<meta name="robots" content="noindex">`)
	assert.Contains(t, rec.Body.String(), `<div id="root"></div>`, "the SPA still renders its own page")
	assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
}

func TestSite_ArticlePageCarriesNewsArticleJSONLD(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	rec := getSite(router, http.MethodGet, "/news/kyiv-news")

	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	open := `<script type="application/ld+json">`
	start := strings.Index(body, open)
	require.NotEqual(t, -1, start, "expected a JSON-LD script tag")
	start += len(open)
	end := strings.Index(body[start:], "</script>")
	require.NotEqual(t, -1, end, "expected the JSON-LD script tag to close")

	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(body[start:start+end]), &data))
	assert.Equal(t, "https://schema.org", data["@context"])
	assert.Equal(t, "NewsArticle", data["@type"])
	assert.Equal(t, "Новина з Києва", data["headline"])
	assert.Equal(t, "SEO-опис новини", data["description"])
	assert.Equal(t, "https://mandat.example/news/kyiv-news", data["url"])
}

func TestSite_RobotsTxt(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	rec := getSite(router, http.MethodGet, "/robots.txt")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "text/plain; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Contains(t, rec.Body.String(), "User-agent: *")
	assert.Contains(t, rec.Body.String(), "Allow: /")
	assert.Contains(t, rec.Body.String(), "Sitemap: https://mandat.example/sitemap.xml")
}

func TestSite_SitemapXML(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	rec := getSite(router, http.MethodGet, "/sitemap.xml")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/xml")
	body := rec.Body.String()
	assert.Contains(t, body, "<urlset")
	assert.Contains(t, body, "https://mandat.example/economics")
	assert.Contains(t, body, "https://mandat.example/ru/economics")
	assert.Contains(t, body, "https://mandat.example/en/economics")
	assert.Contains(t, body, "https://mandat.example/about")
	assert.NotContains(t, body, "https://mandat.example/en/about", "the page has no English text")
	assert.Contains(t, body, "https://mandat.example/news/kyiv-news")
	assert.Contains(t, body, "https://mandat.example/en/news/kyiv-news")
	assert.NotContains(t, body, "https://mandat.example/ru/news/kyiv-news",
		"kyiv-news has no Russian translation")
	assert.Contains(t, body, "https://mandat.example/ru/news/regional-story")
	assert.NotContains(t, body, "draft-secret", "drafts must not appear in the sitemap")
	assert.NotContains(t, body, "/admin/login")
}

func TestSite_SitemapFailureReturns503(t *testing.T) {
	pages := sitePages()
	pages.sitemapErr = errors.New("db down")
	router := setupSiteRouter(t, pages)

	rec := getSite(router, http.MethodGet, "/sitemap.xml")

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

func TestSite_UnknownPathIsNotFoundAndNotIndexed(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	rec := getSite(router, http.MethodGet, "/mandat-404-test-dec22")

	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Contains(t, rec.Body.String(), `<meta name="robots" content="noindex">`)
	assert.Contains(t, rec.Body.String(), `<div id="root"></div>`, "the SPA still renders its own page")
	assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
	assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "script-src 'self' https://*.googletagmanager.com 'sha256-")
}

func TestSite_StaticPageGetsItsOwnMeta(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	rec := getSite(router, http.MethodGet, "/about")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
	body := rec.Body.String()
	assert.NotContains(t, body, "новини, інсайди, аналітика", "the default title must be replaced")
	assert.Contains(t, body, "<title>")
	assert.Contains(t, body, `<meta name="description" content="`)
	assert.Contains(t, body, `<link rel="canonical" href="https://mandat.example/about">`)
	assert.Contains(t, body, `<meta property="og:type" content="website">`)
	assert.Contains(t, body, `<meta property="og:title" content="`)
	assert.Contains(t, body, `<meta property="og:description" content="`)
	assert.Contains(t, body, `<meta property="og:url" content="https://mandat.example/about">`)
	assert.NotContains(t, body, `name="robots"`)
	assert.Contains(t, body, `<div id="root"></div>`)
}

func TestSite_LocalizedStaticPageUsesItsLanguage(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	cases := []struct {
		path       string
		lang       string
		locale     string
		canonical  string
		alternates int
	}{
		{"/ru/politics", "ru", "ru_RU", "https://mandat.example/ru/politics", 4},
		{"/ru/about", "uk", "uk_UA", "https://mandat.example/about", 0},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			rec := getSite(router, http.MethodGet, tc.path)

			require.Equal(t, http.StatusOK, rec.Code)
			body := rec.Body.String()
			assert.Contains(t, body, `<html lang="`+tc.lang+`">`)
			assert.Contains(t, body, `<link rel="canonical" href="`+tc.canonical+`">`)
			assert.Contains(t, body, `<meta property="og:locale" content="`+tc.locale+`">`)
			assert.Equal(t, tc.alternates, strings.Count(body, `rel="alternate" hreflang=`))
			assert.NotContains(t, body, `name="robots"`)
		})
	}
}

func TestSite_HomePageGetsRenderedMeta(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	rec := getSite(router, http.MethodGet, "/")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
	body := rec.Body.String()
	assert.Contains(t, body, `<meta name="description" content="`)
	assert.Regexp(t, `<link rel="canonical" href="https://mandat.example/?"`, body)
	assert.Contains(t, body, `<meta property="og:type" content="website">`)
	assert.NotContains(t, body, `name="robots"`)
	assert.Contains(t, body, `<div id="root"></div>`)
}

func TestSite_AdminPagesAreNoIndex(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	for _, path := range []string{"/admin", "/admin/login"} {
		rec := getSite(router, http.MethodGet, path)

		assert.Equal(t, http.StatusOK, rec.Code, path)
		assert.Contains(t, rec.Body.String(), `<meta name="robots" content="noindex">`, path)
		assert.Contains(t, rec.Body.String(), `<div id="root"></div>`, path)
	}
}

func TestSite_OtherPagesGetIndexUnchanged(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	for _, path := range []string{"/index.html"} {
		rec := getSite(router, http.MethodGet, path)

		assert.Equal(t, http.StatusOK, rec.Code, path)
		assert.Equal(t, siteIndex, rec.Body.String(), path)
		assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"), path)
	}
}

func TestSite_ServesBuiltFiles(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	asset := getSite(router, http.MethodGet, "/assets/index-abc.js")
	require.Equal(t, http.StatusOK, asset.Code)
	assert.Equal(t, "console.log(1)", asset.Body.String())
	assert.Contains(t, asset.Header().Get("Cache-Control"), "immutable")

	icon := getSite(router, http.MethodGet, "/favicon.svg")
	require.Equal(t, http.StatusOK, icon.Code)
	assert.NotContains(t, icon.Header().Get("Cache-Control"), "immutable")
}

func TestSite_PathTraversalStaysInsideTheSite(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	rec := getSite(router, http.MethodGet, "/assets/../../etc/passwd")

	assert.NotContains(t, rec.Body.String(), "root:")
}

func TestSite_APIAndHealthKeepPlainNotFound(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	for _, path := range []string{"/api/unknown", "/api", "/health/unknown"} {
		rec := getSite(router, http.MethodGet, path)

		assert.Equal(t, http.StatusNotFound, rec.Code, path)
		assert.NotContains(t, rec.Body.String(), "<html", path)
	}
}

func TestSite_WriteMethodsAreNotFound(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	rec := getSite(router, http.MethodPost, "/news/kyiv-news")

	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.NotContains(t, rec.Body.String(), "<html")
}

func TestSite_HeadAnswersLikeGet(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	rec := getSite(router, http.MethodHead, "/news/kyiv-news")

	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestSite_NewsSitemapXML(t *testing.T) {
	pages := sitePages()
	published := time.Now().Add(-time.Hour)
	pages.sitemapEntries = []models.SitemapArticle{{
		Slug: "fresh", Langs: []models.Lang{models.LangUA},
		Titles: map[models.Lang]string{models.LangUA: "Свіжа новина"}, PublishedAt: &published,
	}}
	router := setupSiteRouter(t, pages)

	rec := getSite(router, http.MethodGet, "/news-sitemap.xml")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/xml")
	assert.Contains(t, rec.Body.String(), "https://mandat.example/news/fresh")
	assert.Contains(t, rec.Body.String(), "Свіжа новина")
}

func TestSite_NewsSitemapFailureReturns503(t *testing.T) {
	pages := sitePages()
	pages.sitemapErr = errors.New("db down")
	router := setupSiteRouter(t, pages)

	rec := getSite(router, http.MethodGet, "/news-sitemap.xml")

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

func TestSite_CompressesTextResponsesWhenAccepted(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	responses := []struct {
		path   string
		status int
	}{
		{"/", http.StatusOK},
		{"/mandat-404-test-dec22", http.StatusNotFound},
		{"/news/missing", http.StatusNotFound},
		{"/robots.txt", http.StatusOK},
		{"/sitemap.xml", http.StatusOK},
		{"/news-sitemap.xml", http.StatusOK},
		{"/assets/index-abc.js", http.StatusOK},
		{"/assets/index-abc.css", http.StatusOK},
		{"/assets/logo-abc.svg", http.StatusOK},
	}
	encodings := []struct {
		accept  string
		gzipped bool
	}{
		{"gzip", true},
		{"br, gzip;q=0.8", true},
		{"", false},
		{"br", false},
		{"gzip;q=0", false},
		{"br, gzip; q=0", false},
	}

	for _, response := range responses {
		plain := getSite(router, http.MethodGet, response.path)
		require.Equal(t, response.status, plain.Code, response.path)

		for _, encoding := range encodings {
			t.Run(response.path+" "+encoding.accept, func(t *testing.T) {
				rec := getEncoded(router, http.MethodGet, response.path, encoding.accept)

				assert.Equal(t, response.status, rec.Code)
				for _, name := range []string{"Content-Type", "Cache-Control", "Content-Security-Policy"} {
					assert.Equal(t, plain.Header().Get(name), rec.Header().Get(name), name)
				}
				assert.Contains(t, strings.Join(rec.Header().Values("Vary"), ","), "Accept-Encoding")
				body := rec.Body.Bytes()
				if length := rec.Header().Get("Content-Length"); length != "" {
					assert.Equal(t, strconv.Itoa(len(body)), length)
				}

				if !encoding.gzipped {
					assert.Empty(t, rec.Header().Get("Content-Encoding"))
					assert.Equal(t, plain.Body.String(), string(body))

					return
				}
				require.Equal(t, "gzip", rec.Header().Get("Content-Encoding"))
				reader, err := gzip.NewReader(bytes.NewReader(body))
				require.NoError(t, err)
				decoded, err := io.ReadAll(reader)
				require.NoError(t, err)
				assert.Equal(t, plain.Body.String(), string(decoded))
			})
		}
	}
}

func TestSite_HeadAnnouncesCompressionLikeGet(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	for _, path := range []string{"/", "/assets/index-abc.js"} {
		plain := getSite(router, http.MethodGet, path)
		rec := getEncoded(router, http.MethodHead, path, "gzip")

		assert.Equal(t, http.StatusOK, rec.Code, path)
		assert.Equal(t, "gzip", rec.Header().Get("Content-Encoding"), path)
		assert.Contains(t, strings.Join(rec.Header().Values("Vary"), ","), "Accept-Encoding", path)
		assert.Equal(t, plain.Header().Get("Content-Type"), rec.Header().Get("Content-Type"), path)
		assert.NotEqual(t, strconv.Itoa(plain.Body.Len()), rec.Header().Get("Content-Length"),
			"%s: the uncompressed size must not be announced", path)
	}
}

func TestSite_RangeRequestGetsTheFileAsItIs(t *testing.T) {
	router := setupSiteRouter(t, sitePages())
	req := httptest.NewRequest(http.MethodGet, "/assets/index-abc.js", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("Range", "bytes=0-6")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusPartialContent, rec.Code)
	assert.Empty(t, rec.Header().Get("Content-Encoding"))
	assert.Equal(t, "bytes 0-6/14", rec.Header().Get("Content-Range"))
	assert.Equal(t, "console", rec.Body.String())
	assert.Contains(t, strings.Join(rec.Header().Values("Vary"), ","), "Accept-Encoding")
}

func TestSite_OtherResponsesAreNotCompressed(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	cases := []struct {
		path string
		body string
	}{
		{"/assets/font-abc.woff2", "wOF2"},
		{"/favicon.svg", "<svg/>"},
		{"/health/live", `{"status":"ok"}`},
		{"/api/unknown", "404 page not found"},
	}
	for _, tc := range cases {
		rec := getEncoded(router, http.MethodGet, tc.path, "gzip")

		assert.Empty(t, rec.Header().Get("Content-Encoding"), tc.path)
		assert.Equal(t, tc.body, rec.Body.String(), tc.path)
	}
}

func TestSite_ReadsAcceptEncodingWeights(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	cases := []struct {
		accept  string
		gzipped bool
	}{
		{"GZIP", true},
		{"gzip;q=1", true},
		{"gzip;Q=0.5", true},
		{"gzip;q=0.000", false},
		{"gzip;Q=0", false},
		{"br, GZIP; Q=0.000", false},
		{"gzip;q=abc", false},
		{"gzip;q=", false},
	}

	for _, path := range []string{"/robots.txt", "/assets/index-abc.js"} {
		for _, tc := range cases {
			t.Run(path+" "+tc.accept, func(t *testing.T) {
				rec := getEncoded(router, http.MethodGet, path, tc.accept)

				require.Equal(t, http.StatusOK, rec.Code)
				want := ""
				if tc.gzipped {
					want = "gzip"
				}
				assert.Equal(t, want, rec.Header().Get("Content-Encoding"))
			})
		}
	}
}

func TestSite_CompressedAssetIsRevalidatedByModTime(t *testing.T) {
	router := setupSiteRouter(t, sitePages())
	lastModified := siteFileTime.Format(http.TimeFormat)

	cases := []struct {
		name   string
		since  string
		status int
	}{
		{"first download", "", http.StatusOK},
		{"repeated download", "", http.StatusOK},
		{"copy older than the file", siteFileTime.Add(-time.Hour).Format(http.TimeFormat), http.StatusOK},
		{"copy as old as the file", lastModified, http.StatusNotModified},
		{"copy newer than the file", siteFileTime.Add(time.Hour).Format(http.TimeFormat), http.StatusNotModified},
	}

	for _, path := range []string{"/assets/index-abc.js", "/assets/index-abc.css", "/assets/logo-abc.svg"} {
		plain := getSite(router, http.MethodGet, path)
		require.Equal(t, http.StatusOK, plain.Code, path)
		require.Equal(t, lastModified, plain.Header().Get("Last-Modified"), path)

		for _, tc := range cases {
			t.Run(path+" "+tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.Header.Set("Accept-Encoding", "gzip")
				if tc.since != "" {
					req.Header.Set("If-Modified-Since", tc.since)
				}
				rec := httptest.NewRecorder()

				router.ServeHTTP(rec, req)

				require.Equal(t, tc.status, rec.Code)
				assert.Equal(t, plain.Header().Get("Cache-Control"), rec.Header().Get("Cache-Control"))
				assert.Contains(t, strings.Join(rec.Header().Values("Vary"), ","), "Accept-Encoding")
				if tc.status == http.StatusNotModified {
					assert.Empty(t, rec.Body.Bytes())

					return
				}
				assert.Equal(t, lastModified, rec.Header().Get("Last-Modified"))
				assert.Equal(t, plain.Header().Get("Content-Type"), rec.Header().Get("Content-Type"))
				require.Equal(t, "gzip", rec.Header().Get("Content-Encoding"))
				reader, err := gzip.NewReader(rec.Body)
				require.NoError(t, err)
				decoded, err := io.ReadAll(reader)
				require.NoError(t, err)
				assert.Equal(t, plain.Body.String(), string(decoded))
			})
		}
	}
}

func TestSite_ParallelAndCachedRequestsGetTheSameCompressedAsset(t *testing.T) {
	router := setupSiteRouter(t, sitePages())
	recorders := make([]*httptest.ResponseRecorder, 16)

	var wg sync.WaitGroup
	for i := range recorders {
		wg.Go(func() {
			recorders[i] = getEncoded(router, http.MethodGet, "/assets/index-abc.js", "gzip")
		})
	}
	wg.Wait()
	recorders = append(recorders, getEncoded(router, http.MethodGet, "/assets/index-abc.js", "gzip"))

	want := recorders[0].Body.Bytes()
	for i, rec := range recorders {
		require.Equal(t, http.StatusOK, rec.Code, i)
		require.Equal(t, "gzip", rec.Header().Get("Content-Encoding"), i)
		assert.Equal(t, want, rec.Body.Bytes(), i)
	}
	reader, err := gzip.NewReader(bytes.NewReader(want))
	require.NoError(t, err)
	decoded, err := io.ReadAll(reader)
	require.NoError(t, err)
	assert.Equal(t, "console.log(1)", string(decoded))
}

func TestSite_SitemapFailurePageIsCompressed(t *testing.T) {
	pages := sitePages()
	pages.sitemapErr = errors.New("db down")
	router := setupSiteRouter(t, pages)

	for _, path := range []string{"/sitemap.xml", "/news-sitemap.xml"} {
		plain := getSite(router, http.MethodGet, path)
		rec := getEncoded(router, http.MethodGet, path, "gzip")

		require.Equal(t, http.StatusServiceUnavailable, rec.Code, path)
		for _, name := range []string{"Content-Type", "Cache-Control", "Content-Security-Policy"} {
			assert.Equal(t, plain.Header().Get(name), rec.Header().Get(name), "%s %s", path, name)
		}
		assert.Contains(t, strings.Join(rec.Header().Values("Vary"), ","), "Accept-Encoding", path)
		require.Equal(t, "gzip", rec.Header().Get("Content-Encoding"), path)
		reader, err := gzip.NewReader(rec.Body)
		require.NoError(t, err, path)
		decoded, err := io.ReadAll(reader)
		require.NoError(t, err, path)
		assert.Equal(t, plain.Body.String(), string(decoded), path)
	}
}

func TestSite_AlternatesUseTheRequestHostWithoutBaseURL(t *testing.T) {
	router := setupSiteRouterWithBase(t, sitePages(), "")
	req := httptest.NewRequest(http.MethodGet, "/en/politics", nil)
	req.Host = "news.example.org"
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	body := rec.Body.String()
	for hrefLang, url := range map[string]string{
		"uk":        "https://news.example.org/politics",
		"ru":        "https://news.example.org/ru/politics",
		"en":        "https://news.example.org/en/politics",
		"x-default": "https://news.example.org/politics",
	} {
		assert.Contains(t, body, `<link rel="alternate" hreflang="`+hrefLang+`" href="`+url+`">`)
	}
}
