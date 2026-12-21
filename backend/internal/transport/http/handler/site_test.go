package handler_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	pages    map[string]*service.PublishedPage
	oldSlugs map[string]string
	err      error
	lastLang string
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

func setupSiteRouter(t *testing.T, pages *fakeSitePages) http.Handler {
	t.Helper()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, site.IndexFile), []byte(siteIndex), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "assets"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "assets", "index-abc.js"), []byte("console.log(1)"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "favicon.svg"), []byte("<svg/>"), 0o600))

	shell, err := site.LoadShell(dir)
	require.NoError(t, err)

	httpSrv, err := httptransport.New(
		httptransport.HTTPConfig{},
		nil,
		handler.NewHealthHandler(nil),
		handler.NewSiteHandler(pages, shell, dir, siteBaseURL),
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
					CoverURL:        "https://cdn.example.com/cover.webp",
					Status:          models.StatusPublished,
					PublishedAt:     &published,
					UpdatedAt:       published,
				},
				Langs: []models.Lang{models.LangUA, models.LangEN},
			},
		},
		oldSlugs: map[string]string{"old-kyiv": "kyiv-news"},
	}
}

func getSite(router http.Handler, method string, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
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
	assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "script-src 'self' 'sha256-")
	body := rec.Body.String()
	assert.Contains(t, body, "<title>Новина з Києва — МАНДАТ</title>")
	assert.Contains(t, body, `<meta property="og:title" content="Новина з Києва">`)
	assert.Contains(t, body, `<meta property="og:description" content="SEO-опис новини">`)
	assert.Contains(t, body, `<meta property="og:image" content="https://cdn.example.com/cover.webp">`)
	assert.Contains(t, body, `<link rel="canonical" href="https://mandat.example/news/kyiv-news">`)
	assert.Contains(t, body, `hreflang="en" href="https://mandat.example/en/news/kyiv-news"`)
	assert.Contains(t, body, `<div id="root"></div>`)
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

func TestSite_ServiceFailureServesThePlainPage(t *testing.T) {
	pages := sitePages()
	pages.err = errors.New("db down")
	router := setupSiteRouter(t, pages)

	rec := getSite(router, http.MethodGet, "/news/kyiv-news")

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, siteIndex, rec.Body.String())
}

func TestSite_OtherPagesGetIndexUnchanged(t *testing.T) {
	router := setupSiteRouter(t, sitePages())

	for _, path := range []string{"/", "/politics", "/ru/news", "/admin/login", "/index.html"} {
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
