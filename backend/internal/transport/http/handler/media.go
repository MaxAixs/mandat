package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/transport/http"
)

// Cache policies of the kept photos: the redirect is not remembered, so browsers notice
// where the photo is now.
const (
	mediaFileCacheControl     = "public, max-age=300"
	mediaRedirectCacheControl = "no-cache"
)

// MediaFiles finds a photo by its storage key: the file kept by the server, or nil and its
// address in the cloud.
type MediaFiles interface {
	Open(ctx context.Context, key string) (*models.MediaFile, string, error)
}

// MediaHandler serves the photos kept by the server while the cloud storage is unavailable.
type MediaHandler struct {
	files MediaFiles
}

// NewMediaHandler creates a MediaHandler over files.
func NewMediaHandler(files MediaFiles) *MediaHandler {
	return &MediaHandler{files: files}
}

// Register binds the public photo route.
func (h *MediaHandler) Register(r *gin.RouterGroup) {
	r.GET(httptransport.Media+"/*key", h.Serve)
	r.HEAD(httptransport.Media+"/*key", h.Serve)
}

// Serve handles GET and HEAD /media/*key.
func (h *MediaHandler) Serve(c *gin.Context) {
	file, cloudURL, err := h.files.Open(c.Request.Context(), strings.TrimPrefix(c.Param("key"), "/"))
	if err != nil {
		if !errors.Is(err, errs.ErrObjectNotFound) {
			err = fmt.Errorf("%w: %w", errs.ErrServiceUnavailable, err)
		}
		httptransport.WriteError(c, err)

		return
	}
	if file == nil {
		c.Header("Cache-Control", mediaRedirectCacheControl)
		c.Redirect(http.StatusFound, cloudURL)

		return
	}

	c.Header("Cache-Control", mediaFileCacheControl)
	c.Header("Content-Type", file.ContentType)
	// A key never gets other content, so its hash identifies the photo.
	c.Header("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(file.Key))))
	http.ServeContent(c.Writer, c.Request, "", time.Time{}, bytes.NewReader(file.Data))
}
