package handler

import (
	"context"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/service"
	"github.com/maxaixs/mandat/backend/internal/transport/http"
	"github.com/maxaixs/mandat/backend/internal/transport/http/dto"
)

// MediaService is the photo and video behavior used by MediaAdminHandler.
type MediaService interface {
	PresignVideoUpload(ctx context.Context, req service.UploadRequest) (*service.PresignedUpload, error)
	PresignImageUpload(ctx context.Context, req service.UploadRequest) (*service.PresignedUpload, error)
	UploadImage(ctx context.Context, upload service.CoverUpload) (*service.PendingImage, error)
	ListArchiveImages(ctx context.Context, page int, limit int, query string) (*service.ArchiveImagesResult, error)
	AddArchiveImage(ctx context.Context, upload service.ArchiveUpload) (*service.AddedArchiveImage, error)
	DeleteArchiveImage(ctx context.Context, url string) error
}

// A photo sent through the server may take longer than the server's usual timeouts, more so
// when ten of them share a slow link: uploadReadTimeout to receive it, uploadWriteTimeout to
// answer as well.
const (
	uploadReadTimeout  = 10 * time.Minute
	uploadWriteTimeout = uploadReadTimeout + 30*time.Second
)

// MediaAdminHandler exposes the uploads of the article editor and the image archive.
type MediaAdminHandler struct {
	svc         MediaService
	middlewares []gin.HandlerFunc
}

// NewMediaAdminHandler creates a MediaAdminHandler over svc with optional route protection.
func NewMediaAdminHandler(svc MediaService, middlewares ...gin.HandlerFunc) *MediaAdminHandler {
	return &MediaAdminHandler{svc: svc, middlewares: middlewares}
}

// Register binds the upload and archive routes under the admin group.
func (h *MediaAdminHandler) Register(r *gin.RouterGroup) {
	news := r.Group(httptransport.AdminNews)
	news.Use(h.middlewares...)
	news.POST("/video-uploads", h.PresignVideoUpload)
	news.POST("/image-uploads", h.PresignImageUpload)
	news.POST("/image-uploads/file", h.UploadImage)

	images := r.Group(httptransport.AdminImages)
	images.Use(h.middlewares...)
	images.GET("", h.ListArchiveImages)
	images.POST("", h.AddArchiveImage)
	images.DELETE("", h.DeleteArchiveImage)
}

// PresignVideoUpload handles POST /api/admin/news/video-uploads.
func (h *MediaAdminHandler) PresignVideoUpload(c *gin.Context) {
	writePresign(c, h.svc.PresignVideoUpload)
}

// PresignImageUpload handles POST /api/admin/news/image-uploads.
func (h *MediaAdminHandler) PresignImageUpload(c *gin.Context) {
	writePresign(c, h.svc.PresignImageUpload)
}

// UploadImage handles POST /api/admin/news/image-uploads/file: a photo in the form field
// "file", for browsers that cannot reach the cloud storage.
func (h *MediaAdminHandler) UploadImage(c *gin.Context) {
	_, upload, err := bindPhoto(c)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}
	if upload == nil {
		httptransport.WriteError(c, errs.NewValidationError("file", "a photo is required"))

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

// ListArchiveImages handles GET /api/admin/images?page=&limit=&q=: the photos kept in the
// storage, with the article that uses each if any, for the editor's image archive.
func (h *MediaAdminHandler) ListArchiveImages(c *gin.Context) {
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

// AddArchiveImage handles POST /api/admin/images: a photo in the form field "file", or its link
// in "url", with its "caption" and "author", added to the archive itself.
func (h *MediaAdminHandler) AddArchiveImage(c *gin.Context) {
	form, upload, err := bindPhoto(c)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	photo := service.ArchiveUpload{Caption: formField(form, "caption"), Author: formField(form, "author")}
	link := strings.TrimSpace(formField(form, "url"))
	switch {
	case upload != nil:
		defer closeCover(upload)
		photo.File = *upload
	case link != "":
		photo.Link = link
	default:
		httptransport.WriteError(c, errs.NewValidationError("file", "a photo is required"))

		return
	}

	added, err := h.svc.AddArchiveImage(c.Request.Context(), photo)
	if err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.JSON(http.StatusCreated, dto.AddedArchiveImageToResponse(added))
}

// DeleteArchiveImage handles DELETE /api/admin/images?url=: removes a photo added to the
// archive itself; article covers and photos are not deleted here.
func (h *MediaAdminHandler) DeleteArchiveImage(c *gin.Context) {
	if err := h.svc.DeleteArchiveImage(c.Request.Context(), c.Query("url")); err != nil {
		httptransport.WriteError(c, err)

		return
	}

	c.Status(http.StatusOK)
}

// writePresign binds an upload announcement, presigns it and writes the response.
func writePresign(
	c *gin.Context,
	presign func(ctx context.Context, req service.UploadRequest) (*service.PresignedUpload, error),
) {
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

// bindPhoto reads a form and its photo in "file", nil when there is none; the caller closes it.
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

	return form, upload, nil
}
