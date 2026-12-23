package handler_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/service"
	httptransport "github.com/maxaixs/mandat/backend/internal/transport/http"
	"github.com/maxaixs/mandat/backend/internal/transport/http/handler"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Photos added to the image archive ---

const archiveUploadPath = "/api/admin/images"

var archiveCredits = []multipartField{{"caption", "Кіт на даху"}, {"author", "Олена"}}

func addedArchiveImage(onServer bool) *service.AddedArchiveImage {
	return &service.AddedArchiveImage{
		OnServer: onServer,
		Image: &models.ArchiveImage{
			URL:           "https://cdn.example.com/archive/0123456789abcdef0123456789abcdef.webp",
			Kind:          models.ArchiveKindUpload,
			Caption:       "Кіт на даху",
			Author:        "Олена",
			NewsCreatedAt: time.Date(2026, 12, 23, 10, 30, 0, 0, time.UTC),
		},
	}
}

func TestArchiveImageUpload_Returns201WithTheItem(t *testing.T) {
	for storedOn, onServer := range map[string]bool{"cloud": false, "server": true} {
		t.Run(storedOn, func(t *testing.T) {
			router, stub := setupRecordingRouter(t)
			stub.addedArchive = addedArchiveImage(onServer)
			body, contentType := buildMultipartBody(t, archiveCredits, uploadedPhoto)

			rec := doMultipartRequest(t, router, http.MethodPost, archiveUploadPath, body, contentType)

			require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
			assert.JSONEq(t, `{
				"url": "https://cdn.example.com/archive/0123456789abcdef0123456789abcdef.webp",
				"kind": "upload",
				"caption": "Кіт на даху",
				"author": "Олена",
				"news_slug": "",
				"news_title": "",
				"news_created_at": "2026-12-23T10:30:00Z",
				"stored_on": "`+storedOn+`"
			}`, rec.Body.String())
			require.Len(t, stub.archiveUploads, 1)
			got := stub.archiveUploads[0]
			assert.Equal(t, "Кіт на даху", got.Caption)
			assert.Equal(t, "Олена", got.Author)
			assert.Equal(t, "photo.jpg", got.File.Filename)
			assert.Equal(t, int64(len(uploadedPhoto.body)), got.File.Size)
			assert.Equal(t, uploadedPhoto.body, stub.archiveBodies[0])
		})
	}
}

func TestArchiveImageUpload_WithoutFile_Returns400(t *testing.T) {
	noFile, noFileType := buildMultipartBody(t, archiveCredits, nil)

	tests := []struct {
		name        string
		body        []byte
		contentType string
	}{
		{"only the credits", noFile, noFileType},
		{"not a multipart form", []byte(`{}`), "application/json"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, stub := setupRecordingRouter(t)

			rec := doMultipartRequest(t, router, http.MethodPost, archiveUploadPath, tt.body, tt.contentType)

			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Empty(t, stub.archiveUploads)
		})
	}
}

func TestArchiveImageUpload_SizeLimits(t *testing.T) {
	tests := []struct {
		name  string
		size  int
		code  int
		calls int
	}{
		{"a photo of the largest size passes", service.MaxCoverBytes, http.StatusCreated, 1},
		{"one byte more is refused", service.MaxCoverBytes + 1, http.StatusRequestEntityTooLarge, 0},
		{"a body over the request limit is refused", 12 << 20, http.StatusRequestEntityTooLarge, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, stub := setupRecordingRouter(t)
			stub.addedArchive = addedArchiveImage(false)
			photo := *uploadedPhoto
			photo.size = tt.size
			body, contentType := buildMultipartBody(t, archiveCredits, &photo)

			rec := doMultipartRequest(t, router, http.MethodPost, archiveUploadPath, body, contentType)

			require.Equal(t, tt.code, rec.Code, rec.Body.String())
			require.Len(t, stub.archiveUploads, tt.calls)
			if tt.calls > 0 {
				assert.Len(t, stub.archiveBodies[0], tt.size)
			}
		})
	}
}

func TestArchiveImageUpload_MiddlewareBlocks_Returns401(t *testing.T) {
	block := func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) }
	stub := &recordingNewsService{}
	httpSrv, err := httptransport.New(httptransport.HTTPConfig{
		AllowedOrigins: []string{allowedOrigin},
	}, nil, handler.NewNewsHandler(stub, block))
	require.NoError(t, err)
	body, contentType := buildMultipartBody(t, archiveCredits, uploadedPhoto)

	rec := doMultipartRequest(t, httpSrv.Handler(), http.MethodPost, archiveUploadPath, body, contentType)

	require.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
	assert.Empty(t, stub.archiveUploads)
}

// AddArchiveImage is not exercised through these doubles.
func (s *stubNewsVideoService) AddArchiveImage(
	_ context.Context,
	_ service.ArchiveUpload,
) (*service.AddedArchiveImage, error) {
	return nil, nil
}

func (s *stubNewsImageService) AddArchiveImage(
	_ context.Context,
	_ service.ArchiveUpload,
) (*service.AddedArchiveImage, error) {
	return nil, nil
}

func (s *translationRecordingService) AddArchiveImage(
	_ context.Context,
	_ service.ArchiveUpload,
) (*service.AddedArchiveImage, error) {
	return nil, nil
}
