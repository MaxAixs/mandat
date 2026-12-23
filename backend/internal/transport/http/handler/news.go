// Package handler contains the HTTP handlers of the API.
package handler

import (
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/service"
	"github.com/maxaixs/mandat/backend/internal/transport/http"
	"github.com/maxaixs/mandat/backend/internal/transport/http/dto"
)

// NewsService is the news administration behavior used by NewsHandler.
type NewsService interface {
	PresignVideoUpload(ctx context.Context, req service.UploadRequest) (*service.PresignedUpload, error)
	PresignImageUpload(ctx context.Context, req service.UploadRequest) (*service.PresignedUpload, error)
	UploadImage(ctx context.Context, upload service.CoverUpload) (*service.PendingImage, error)
	Create(ctx context.Context, input service.NewsInput) (*models.News, error)
	GetBySlug(ctx context.Context, slug string) (*models.News, error)
	List(ctx context.Context, page int, limit int, status string, category string) (*service.ListResult, error)
	Update(ctx context.Context, slug string, input service.NewsInput) (*models.News, error)
	Delete(ctx context.Context, slug string) error
	SaveTranslation(ctx context.Context, slug string, lang string, text models.TranslationText) (*models.News, error)
	Retranslate(ctx context.Context, slug string, lang string) (*models.News, error)
	ListArchiveImages(ctx context.Context, page int, limit int, query string) (*service.ArchiveImagesResult, error)
	AddArchiveImage(ctx context.Context, upload service.ArchiveUpload) (*service.AddedArchiveImage, error)
	CheckSEO(ctx context.Context, title string, metaDescription string, slug string, newSlug string) (models.SEODuplicates, error)
}

// A photo sent through the server may take longer than the server's usual timeouts, more so
// when ten of them share a slow link: uploadReadTimeout to receive it, uploadWriteTimeout to
// answer as well.
const (
	uploadReadTimeout  = 10 * time.Minute
	uploadWriteTimeout = uploadReadTimeout + 30*time.Second
)

// NewsHandler exposes news administration endpoints.
type NewsHandler struct {
	svc         NewsService
	middlewares []gin.HandlerFunc
}

// NewNewsHandler creates a NewsHandler over svc with optional route protection.
func NewNewsHandler(svc NewsService, middlewares ...gin.HandlerFunc) *NewsHandler {
	return &NewsHandler{svc: svc, middlewares: middlewares}
}

// Register binds the news routes under the admin group.
func (h *NewsHandler) Register(r *gin.RouterGroup) {
	news := r.Group(httptransport.AdminNews)
	news.Use(h.middlewares...)
	news.POST("", h.Create)
	news.GET("", h.List)
	news.GET("/:slug", h.GetBySlug)
	news.PUT("/:slug", h.Update)
	news.DELETE("/:slug", h.Delete)
	news.POST("/video-uploads", h.PresignVideoUpload)
	news.POST("/image-uploads", h.PresignImageUpload)
	news.POST("/image-uploads/file", h.UploadImage)
	news.POST("/seo-check", h.CheckSEO)
	news.PUT("/:slug/translations/:lang", h.SaveTranslation)
	news.POST("/:slug/translations/:lang/retranslate", h.Retranslate)

	images := r.Group(httptransport.AdminImages)
	images.Use(h.middlewares...)
	images.GET("", h.ListArchiveImages)
	images.POST("", h.AddArchiveImage)
}

// Create handles POST /api/admin/news.
func (h *NewsHandler) Create(c *gin.Context) {
	input, err := h.bindInput(c)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}
	defer closeCover(input.Cover)

	news, err := h.svc.Create(c.Request.Context(), input)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusCreated, dto.NewsToResponse(news))
}

// List handles GET /api/admin/news.
func (h *NewsHandler) List(c *gin.Context) {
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

	result, err := h.svc.List(c.Request.Context(), page, limit, c.Query("status"), c.Query("category"))
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	items := make([]*dto.NewsResponse, 0, len(result.Items))
	for _, news := range result.Items {
		items = append(items, dto.NewsToResponse(news))
	}

	c.JSON(http.StatusOK, dto.ListResponse{
		Items:   items,
		Page:    result.Page,
		Limit:   result.Limit,
		HasMore: result.HasMore,
	})
}

// ListArchiveImages handles GET /api/admin/images?page=&limit=&q=: the photos kept in the
// storage, with the article that uses each if any, for the editor's image archive.
func (h *NewsHandler) ListArchiveImages(c *gin.Context) {
	page, err := queryInt(c, "page", 1)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	limit, err := queryInt(c, "limit", service.DefaultArchiveLimit)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	result, err := h.svc.ListArchiveImages(c.Request.Context(), page, limit, c.Query("q"))
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusOK, dto.ArchiveImagesToResponse(result))
}

// AddArchiveImage handles POST /api/admin/images: a photo in the form field "file" with its
// "caption" and "author", added to the archive itself.
func (h *NewsHandler) AddArchiveImage(c *gin.Context) {
	form, upload, err := bindPhoto(c)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}
	defer closeCover(upload)

	added, err := h.svc.AddArchiveImage(c.Request.Context(), service.ArchiveUpload{
		File:    *upload,
		Caption: formField(form, "caption"),
		Author:  formField(form, "author"),
	})
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusCreated, dto.AddedArchiveImageToResponse(added))
}

// GetBySlug handles GET /api/admin/news/:slug.
func (h *NewsHandler) GetBySlug(c *gin.Context) {
	news, err := h.svc.GetBySlug(c.Request.Context(), c.Param("slug"))
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusOK, dto.NewsToResponse(news))
}

// Update handles PUT /api/admin/news/:slug.
func (h *NewsHandler) Update(c *gin.Context) {
	input, err := h.bindInput(c)
	if err != nil {
		httptransport.WriteError(c, err)
		return
	}
	defer closeCover(input.Cover)

	news, err := h.svc.Update(c.Request.Context(), c.Param("slug"), input)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusOK, dto.NewsToResponse(news))
}

// Delete handles DELETE /api/admin/news/:slug.
func (h *NewsHandler) Delete(c *gin.Context) {
	if err := h.svc.Delete(c.Request.Context(), c.Param("slug")); err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.Status(http.StatusOK)
}

// bindInput decodes JSON bodies as before and accepts multipart forms
// carrying the same fields plus an optional cover file part.
func (h *NewsHandler) bindInput(c *gin.Context) (service.NewsInput, error) {
	if !isMultipart(c) {
		var req dto.NewsRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			return service.NewsInput{}, bindError(err)
		}

		return req.ToInput(), nil
	}

	form, err := c.MultipartForm()
	if err != nil {
		return service.NewsInput{}, bindError(err)
	}

	req := dto.NewsRequest{
		Slug:            formField(form, "slug"),
		Category:        formField(form, "category"),
		Title:           formField(form, "title"),
		TabTitle:        formField(form, "tab_title"),
		Description:     formField(form, "description"),
		Text:            formField(form, "text"),
		MetaDescription: formField(form, "meta_description"),
		Tags:            form.Value["tags"],
		Language:        formField(form, "language"),
		Status:          formField(form, "status"),
		CoverURL:        formField(form, "cover_url"),
		CoverCaption:    formField(form, "cover_caption"),
		CoverAuthor:     formField(form, "cover_author"),
		CoverFileName:   formField(form, "cover_file_name"),
		Source:          formField(form, "source"),
		SourceURL:       formField(form, "source_url"),
		VideoKey:        formField(form, "video_key"),
		VideoURL:        formField(form, "video_url"),
		VideoCaption:    formField(form, "video_caption"),
		Images:          formImages(form),
	}

	mainEvent, err := parseBoolField(formField(form, "main_event"))
	if err != nil {
		return service.NewsInput{}, err
	}
	req.MainEvent = mainEvent

	hero, err := parseBoolField(formField(form, "hero"))
	if err != nil {
		return service.NewsInput{}, err
	}
	req.Hero = hero

	if raw := formField(form, "publish_at"); raw != "" {
		publishAt, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return service.NewsInput{}, errs.ErrInvalidInput
		}
		req.PublishAt = &publishAt
	}

	input := req.ToInput()

	cover, err := openUpload(form, "cover")
	if err != nil {
		return service.NewsInput{}, err
	}
	input.Cover = cover

	return input, nil
}

// PresignVideoUpload handles POST /api/admin/news/video-uploads.
func (h *NewsHandler) PresignVideoUpload(c *gin.Context) {
	writePresign(c, h.svc.PresignVideoUpload)
}

// PresignImageUpload handles POST /api/admin/news/image-uploads.
func (h *NewsHandler) PresignImageUpload(c *gin.Context) {
	writePresign(c, h.svc.PresignImageUpload)
}

// UploadImage handles POST /api/admin/news/image-uploads/file: a photo in the form field
// "file", for browsers that cannot reach the cloud storage.
func (h *NewsHandler) UploadImage(c *gin.Context) {
	_, upload, err := bindPhoto(c)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}
	defer closeCover(upload)

	image, err := h.svc.UploadImage(c.Request.Context(), *upload)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusCreated, dto.PendingImageToResponse(image))
}

// SaveTranslation handles PUT /api/admin/news/:slug/translations/:lang: a hand-edited
// translation; responds with the article and its translations.
func (h *NewsHandler) SaveTranslation(c *gin.Context) {
	var req dto.TranslationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httptransport.WriteError(c, bindError(err))

		return
	}

	news, err := h.svc.SaveTranslation(c.Request.Context(), c.Param("slug"), c.Param("lang"), req.ToText())
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusOK, dto.NewsToResponse(news))
}

// CheckSEO handles POST /api/admin/news/seo-check: whether another article already uses the
// title, the SEO description or the requested link.
func (h *NewsHandler) CheckSEO(c *gin.Context) {
	var req dto.SEOCheckRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httptransport.WriteError(c, bindError(err))

		return
	}

	duplicates, err := h.svc.CheckSEO(c.Request.Context(), req.Title, req.MetaDescription, req.Slug, req.NewSlug)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusOK, dto.SEOCheckResponse{
		TitleTaken:           duplicates.Title,
		MetaDescriptionTaken: duplicates.MetaDescription,
		SlugTaken:            duplicates.Slug,
	})
}

// Retranslate handles POST /api/admin/news/:slug/translations/:lang/retranslate;
// responds with the article and its translations.
func (h *NewsHandler) Retranslate(c *gin.Context) {
	news, err := h.svc.Retranslate(c.Request.Context(), c.Param("slug"), c.Param("lang"))
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusOK, dto.NewsToResponse(news))
}

// isMultipart reports multipart form submissions.
// Media types are case-insensitive, so the header is lowered first.
func isMultipart(c *gin.Context) bool {
	return strings.HasPrefix(strings.ToLower(c.GetHeader("Content-Type")), "multipart/form-data")
}

// formField returns the first value of a multipart text field.
func formField(form *multipart.Form, name string) string {
	values := form.Value[name]
	if len(values) == 0 {
		return ""
	}

	return values[0]
}

// formImages reads the multipart image list: repeated "images" values with the optional
// "image_captions" and "image_authors" aligned to them. No "images" keeps the current images.
func formImages(form *multipart.Form) []dto.ImageRequest {
	urls, ok := form.Value["images"]
	if !ok {
		return nil
	}

	captions, authors := form.Value["image_captions"], form.Value["image_authors"]
	images := make([]dto.ImageRequest, 0, len(urls))
	for i, url := range urls {
		image := dto.ImageRequest{URL: url}
		if i < len(captions) {
			image.Caption = captions[i]
		}
		if i < len(authors) {
			image.Author = authors[i]
		}
		images = append(images, image)
	}

	return images
}

// parseBoolField reads a form checkbox value.
// Empty means unchecked; anything else must parse or the input is invalid.
func parseBoolField(raw string) (bool, error) {
	if raw == "" {
		return false, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, errs.ErrInvalidInput
	}

	return value, nil
}

// bindPhoto reads a form with a required photo in "file"; the caller closes the photo.
func bindPhoto(c *gin.Context) (*multipart.Form, *service.CoverUpload, error) {
	// A writer without deadlines (a test recorder) has none to extend.
	deadlines, now := http.NewResponseController(c.Writer), time.Now()
	_ = deadlines.SetReadDeadline(now.Add(uploadReadTimeout))
	_ = deadlines.SetWriteDeadline(now.Add(uploadWriteTimeout))

	form, err := c.MultipartForm()
	if err != nil {
		return nil, nil, bindError(err)
	}
	upload, err := openUpload(form, "file")
	if err != nil {
		return nil, nil, err
	}
	if upload == nil {
		return nil, nil, errs.NewValidationError("file", "a photo is required")
	}

	return form, upload, nil
}

// openUpload extracts the optional image file part named field. A missing part
// is not an error; the caller closes the returned body after the service call.
// Oversized files fail here, before the service reads them.
func openUpload(form *multipart.Form, field string) (*service.CoverUpload, error) {
	files := form.File[field]
	if len(files) == 0 {
		return nil, nil
	}

	fh := files[0]
	if fh.Size > service.MaxCoverBytes {
		return nil, errs.ErrPayloadTooLarge
	}

	f, err := fh.Open()
	if err != nil {
		return nil, errs.ErrInvalidInput
	}

	return &service.CoverUpload{
		Body:        f,
		Filename:    fh.Filename,
		ContentType: fh.Header.Get("Content-Type"),
		Size:        fh.Size,
	}, nil
}

// closeCover releases the uploaded cover file after the service call.
func closeCover(cover *service.CoverUpload) {
	if cover == nil || cover.Body == nil {
		return
	}
	if closer, ok := cover.Body.(io.Closer); ok {
		_ = closer.Close()
	}
}

// bindError classifies a request binding failure.
func bindError(err error) error {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return errs.ErrPayloadTooLarge
	}

	return errs.ErrInvalidInput
}

// queryInt parses a numeric query parameter, falling back to fallback.
func queryInt(c *gin.Context, name string, fallback int) (int, error) {
	raw := c.Query(name)
	if raw == "" {
		return fallback, nil
	}

	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, errs.ErrInvalidInput
	}

	return value, nil
}

// writePresign binds an upload announcement, presigns it and writes the response.
func writePresign(c *gin.Context, presign func(ctx context.Context, req service.UploadRequest) (*service.PresignedUpload, error)) {
	var req dto.UploadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httptransport.WriteError(c, bindError(err))

		return
	}

	upload, err := presign(c.Request.Context(), req.ToInput())
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusOK, dto.UploadToResponse(upload))
}
