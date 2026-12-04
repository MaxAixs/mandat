package handler

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/service"
	"github.com/maxaixs/mandat/backend/internal/transport/http"
	"github.com/maxaixs/mandat/backend/internal/transport/http/dto"
	"github.com/maxaixs/mandat/backend/internal/transport/http/routes"
)

// PublicNewsService is the published-news behavior used by PublicNewsHandler.
type PublicNewsService interface {
	GetPublishedBySlug(ctx context.Context, slug string, lang string) (*models.News, error)
	ListPublished(ctx context.Context, page int, limit int, category string, lang string) (*service.ListResult, error)
	ListHomeFeed(ctx context.Context, page int, limit int, lang string) (*service.ListResult, error)
	GetHero(ctx context.Context, lang string) (*models.News, error)
	SearchPublished(ctx context.Context, query string, lang string, limit int) (*service.ListResult, error)
}

// PublicNewsHandler exposes published news to the public site.
type PublicNewsHandler struct {
	svc              PublicNewsService
	viewerMiddleware []gin.HandlerFunc
}

// NewPublicNewsHandler creates a PublicNewsHandler over svc.
func NewPublicNewsHandler(
	svc PublicNewsService,
	viewerMiddleware ...gin.HandlerFunc,
) *PublicNewsHandler {
	return &PublicNewsHandler{svc: svc, viewerMiddleware: viewerMiddleware}
}

// Register binds the public news routes.
func (h *PublicNewsHandler) Register(r *gin.RouterGroup) {
	news := r.Group(routes.PublicNews)
	news.GET("", h.List)
	news.GET("/search", h.Search)
	news.GET("/home", h.HomeFeed)
	news.GET("/hero", h.Hero)

	detailHandlers := append(h.viewerMiddleware, h.GetBySlug)
	news.GET("/:slug", detailHandlers...)
}

// GetBySlug handles GET /api/news/:slug?lang= and returns one published article.
func (h *PublicNewsHandler) GetBySlug(c *gin.Context) {
	news, err := h.svc.GetPublishedBySlug(c.Request.Context(), c.Param("slug"), c.Query("lang"))
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusOK, dto.NewsToPublicDetailResponse(news))
}

// List handles GET /api/news?lang= and returns only published articles.
func (h *PublicNewsHandler) List(c *gin.Context) {
	page, err := queryInt(c, "page", 1)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	limit, err := queryInt(c, "limit", service.DefaultPageLimit)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	result, err := h.svc.ListPublished(c.Request.Context(), page, limit, c.Query("category"), c.Query("lang"))
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusOK, publicListResponse(result))
}

// HomeFeed handles GET /api/news/home?lang=: the home-page cards without the hero article.
func (h *PublicNewsHandler) HomeFeed(c *gin.Context) {
	page, err := queryInt(c, "page", 1)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	limit, err := queryInt(c, "limit", service.DefaultPageLimit)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	result, err := h.svc.ListHomeFeed(c.Request.Context(), page, limit, c.Query("lang"))
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusOK, publicListResponse(result))
}

// Hero handles GET /api/news/hero?lang=: the home-page hero article, or null.
func (h *PublicNewsHandler) Hero(c *gin.Context) {
	news, err := h.svc.GetHero(c.Request.Context(), c.Query("lang"))
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusOK, dto.PublicHeroResponse{Item: dto.NewsToPublicResponse(news)})
}

// Search handles GET /api/news/search?q=&lang= and returns title suggestions.
func (h *PublicNewsHandler) Search(c *gin.Context) {
	limit, err := queryInt(c, "limit", service.DefaultSearchLimit)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	result, err := h.svc.SearchPublished(c.Request.Context(), c.Query("q"), c.Query("lang"), limit)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	items := make([]*dto.PublicNewsResponse, 0, len(result.Items))
	for _, news := range result.Items {
		items = append(items, dto.NewsToPublicResponse(news))
	}

	c.JSON(http.StatusOK, dto.PublicNewsListResponse{
		Items:   items,
		Page:    result.Page,
		Limit:   result.Limit,
		HasMore: result.HasMore,
	})
}

// publicListResponse maps a page of published articles onto its public payload.
func publicListResponse(result *service.ListResult) dto.PublicNewsListResponse {
	items := make([]*dto.PublicNewsResponse, 0, len(result.Items))
	for _, news := range result.Items {
		items = append(items, dto.NewsToPublicResponse(news))
	}

	return dto.PublicNewsListResponse{
		Items:   items,
		Page:    result.Page,
		Limit:   result.Limit,
		HasMore: result.HasMore,
	}
}
