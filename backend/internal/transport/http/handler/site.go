package handler

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/service"
	"github.com/maxaixs/mandat/backend/internal/transport/http"
	"github.com/maxaixs/mandat/backend/internal/transport/http/site"
)

// Cache policies of the site responses.
const (
	// htmlCacheControl makes browsers revalidate pages, so a deploy's new asset names load at once.
	htmlCacheControl = "no-cache"
	// assetCacheControl is for Vite's content-hashed files, which never change under one name.
	assetCacheControl = "public, max-age=31536000, immutable"
	// fileCacheControl is for the other built files (icons, robots.txt).
	fileCacheControl = "public, max-age=300"
)

// assetsPrefix is Vite's output folder of content-hashed files.
const assetsPrefix = "/assets/"

const htmlContentType = "text/html; charset=utf-8"

// reservedPrefixes keep their plain 404 instead of the site page.
var reservedPrefixes = []string{httptransport.API, httptransport.Health}

// SitePageService is the article lookup and sitemap source used by SiteHandler.
type SitePageService interface {
	GetPublishedPage(ctx context.Context, slug string, lang string) (*service.PublishedPage, error)
	ListPublishedSitemap(ctx context.Context) ([]models.SitemapArticle, error)
}

// SiteHandler serves the built frontend for every request no API route matches and writes an
// article's title, description and link-preview tags into its page.
type SiteHandler struct {
	svc     SitePageService
	shell   *site.Shell
	dir     string
	baseURL string
}

// NewSiteHandler creates a SiteHandler over the built frontend in dir.
func NewSiteHandler(svc SitePageService, shell *site.Shell, dir string, baseURL string) *SiteHandler {
	return &SiteHandler{svc: svc, shell: shell, dir: dir, baseURL: baseURL}
}

// Register binds no routes: the site answers through Fallback.
func (h *SiteHandler) Register(*gin.RouterGroup) {}

// Fallback answers the requests no route matches: a built file, an article page or index.html.
func (h *SiteHandler) Fallback(c *gin.Context) {
	requestPath := c.Request.URL.Path
	method := c.Request.Method
	if (method != http.MethodGet && method != http.MethodHead) || isReservedPath(requestPath) {
		c.String(http.StatusNotFound, "404 page not found")

		return
	}

	if requestPath == "/robots.txt" {
		h.serveRobots(c)
		return
	}
	if requestPath == "/sitemap.xml" {
		h.serveSitemap(c)
		return
	}
	if requestPath == "/news-sitemap.xml" {
		h.serveNewsSitemap(c)
		return
	}
	if h.serveFile(c, requestPath) {
		return
	}
	if lang, slug, ok := site.ParseArticlePath(requestPath); ok {
		h.serveArticle(c, lang, slug)
		return
	}
	if requestPath == "/"+site.IndexFile {
		h.writePage(c, http.StatusOK, h.shell.Raw())
		return
	}

	lang, route, _ := site.ParseLangPath(requestPath)
	if meta, ok := site.PageMeta(h.publicBase(c), lang, route); ok {
		h.writePage(c, http.StatusOK, h.shell.Render(meta))
		return
	}
	h.writePage(c, http.StatusNotFound, h.shell.Render(site.NotFoundMeta(h.shell.DefaultTitle())))
}

// serveRobots writes the public robots.txt pointing at the sitemap.
func (h *SiteHandler) serveRobots(c *gin.Context) {
	c.Header("Cache-Control", fileCacheControl)
	c.Data(http.StatusOK, "text/plain; charset=utf-8", site.Robots(h.publicBase(c)))
}

// serveSitemap writes sitemap.xml from the published articles.
func (h *SiteHandler) serveSitemap(c *gin.Context) {
	h.writeSitemap(c, site.Sitemap)
}

// serveNewsSitemap writes the Google News sitemap of the latest articles.
func (h *SiteHandler) serveNewsSitemap(c *gin.Context) {
	h.writeSitemap(c, func(baseURL string, entries []models.SitemapArticle) []byte {
		return site.NewsSitemap(baseURL, entries, time.Now())
	})
}

// writeSitemap builds a sitemap from the published articles; a lookup failure is a 503.
func (h *SiteHandler) writeSitemap(c *gin.Context, build func(string, []models.SitemapArticle) []byte) {
	entries, err := h.svc.ListPublishedSitemap(c.Request.Context())
	if err != nil {
		h.writePage(c, http.StatusServiceUnavailable, h.shell.Render(site.NotFoundMeta(h.shell.DefaultTitle())))
		return
	}

	c.Header("Cache-Control", fileCacheControl)
	c.Data(http.StatusOK, "application/xml; charset=utf-8", build(h.publicBase(c), entries))
}

// publicBase returns the configured origin, else https:// plus the request host.
func (h *SiteHandler) publicBase(c *gin.Context) string {
	if h.baseURL != "" {
		return h.baseURL
	}

	return "https://" + c.Request.Host
}

// serveFile serves an existing built file other than index.html; false means there is none.
func (h *SiteHandler) serveFile(c *gin.Context, requestPath string) bool {
	clean := path.Clean("/" + requestPath)
	if clean == "/" || clean == "/"+site.IndexFile {
		return false
	}

	file := filepath.Join(h.dir, filepath.FromSlash(clean))
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}

	cacheControl := fileCacheControl
	if strings.HasPrefix(clean, assetsPrefix) {
		cacheControl = assetCacheControl
	}
	c.Header("Cache-Control", cacheControl)
	c.File(file)

	return true
}

// serveArticle writes the article's tags into the page, redirects an old slug to the current
// one, and marks a missing article as not found. Other failures serve the plain page.
func (h *SiteHandler) serveArticle(c *gin.Context, lang models.Lang, slug string) {
	page, err := h.svc.GetPublishedPage(c.Request.Context(), slug, string(lang))
	switch {
	case errors.Is(err, errs.ErrNewsNotFound):
		h.writePage(c, http.StatusNotFound, h.shell.Render(site.NotFoundMeta(h.shell.DefaultTitle())))

		return
	case err != nil:
		// The service has logged the failure; a temporary outage is a 503 and not indexed.
		h.writePage(c, http.StatusServiceUnavailable, h.shell.Render(site.NotFoundMeta(h.shell.DefaultTitle())))

		return
	}

	if page.News.Slug != slug {
		location := site.ArticlePath(lang, page.News.Slug)
		if c.Request.URL.RawQuery != "" {
			location += "?" + c.Request.URL.RawQuery
		}
		c.Redirect(http.StatusMovedPermanently, location)

		return
	}

	h.writePage(c, http.StatusOK, h.shell.Render(site.ArticleMeta(h.baseURL, page.News, page.Langs)))
}

// writePage sends a site page with the page CSP in place of the API's.
func (h *SiteHandler) writePage(c *gin.Context, status int, body []byte) {
	c.Header("Cache-Control", htmlCacheControl)
	c.Header("Content-Security-Policy", h.shell.ContentSecurityPolicy())
	c.Data(status, htmlContentType, body)
}

// isReservedPath reports the API and health paths.
func isReservedPath(requestPath string) bool {
	for _, prefix := range reservedPrefixes {
		if requestPath == prefix || strings.HasPrefix(requestPath, prefix+"/") {
			return true
		}
	}

	return false
}
