package handler_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/service"
	httptransport "github.com/maxaixs/mandat/backend/internal/transport/http"
	"github.com/maxaixs/mandat/backend/internal/transport/http/handler"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Image archive: stored covers and photos for the editor ---

func TestAdminImageArchive_ListsImages(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	createdAt := time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)
	stub.archiveResult = &service.ArchiveImagesResult{
		Items: []*models.ArchiveImage{{
			URL:           "https://cdn.example.com/images/kit-12345678.webp",
			Kind:          models.ArchiveKindImage,
			Caption:       "Кіт на даху",
			Author:        "Олена",
			NewsSlug:      "pro-kota",
			NewsTitle:     "Про кота",
			NewsCreatedAt: createdAt,
		}},
		Page:    2,
		Limit:   5,
		HasMore: true,
	}

	rec := doRequest(t, router, http.MethodGet, "/api/admin/images?page=2&limit=5&q="+url.QueryEscape("кіт"), "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, []archiveCall{{page: 2, limit: 5, query: "кіт"}}, stub.archiveCalls)
	assert.JSONEq(t, `{
		"items": [{
			"url": "https://cdn.example.com/images/kit-12345678.webp",
			"kind": "image",
			"caption": "Кіт на даху",
			"author": "Олена",
			"news_slug": "pro-kota",
			"news_title": "Про кота",
			"news_created_at": "2026-12-10T09:30:00Z"
		}],
		"page": 2,
		"limit": 5,
		"has_more": true
	}`, rec.Body.String())
}

func TestAdminImageArchive_DefaultsAndEmptyList(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	stub.archiveResult = &service.ArchiveImagesResult{Page: 1, Limit: service.DefaultArchiveLimit}

	rec := doRequest(t, router, http.MethodGet, "/api/admin/images", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, []archiveCall{{page: 1, limit: service.DefaultArchiveLimit}}, stub.archiveCalls)
	assert.JSONEq(t, fmt.Sprintf(`{"items":[],"page":1,"limit":%d,"has_more":false}`, service.DefaultArchiveLimit),
		rec.Body.String())
}

func TestAdminImageArchive_RejectsBadPage(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/images?page=abc", "")

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Empty(t, stub.archiveCalls)
}

func TestAdminImageArchive_ShowsServiceError(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	stub.archiveErr = errs.NewValidationError("q", "the search query is too long")

	rec := doRequest(t, router, http.MethodGet, "/api/admin/images?q=x", "")

	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

// --- Photos sent through the server ---

// --- Photos sent through the server ---

const imageFileUploadPath = "/api/admin/news/image-uploads/file"

var uploadedPhoto = &multipartFile{
	field:       "file",
	filename:    "photo.jpg",
	contentType: "image/jpeg",
	body:        []byte{0xFF, 0xD8, 0xFF, 0xE0, 'J', 'F', 'I', 'F'},
}

func TestNewsImageFileUpload_Returns201WithPlace(t *testing.T) {
	tests := []struct {
		name     string
		onServer bool
		storedOn string
	}{
		{"cloud storage took the photo", false, "cloud"},
		{"the server kept the photo", true, "server"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, stub := setupRecordingRouter(t)
			stub.pendingImage = &service.PendingImage{Key: imagePendingKey, OnServer: tt.onServer}
			body, contentType := buildMultipartBody(t, nil, uploadedPhoto)

			rec := doMultipartRequest(t, router, http.MethodPost, imageFileUploadPath, body, contentType)

			require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
			assert.JSONEq(t, `{"key":"`+imagePendingKey+`","stored_on":"`+tt.storedOn+`"}`, rec.Body.String())
			require.Len(t, stub.uploads, 1)
			assert.Equal(t, "photo.jpg", stub.uploads[0].Filename)
			assert.Equal(t, "image/jpeg", stub.uploads[0].ContentType)
			assert.Equal(t, int64(len(uploadedPhoto.body)), stub.uploads[0].Size)
			assert.Equal(t, uploadedPhoto.body, stub.uploadBodies[0])
		})
	}
}

func TestNewsImageFileUpload_WithoutFile_Returns400(t *testing.T) {
	otherField := *uploadedPhoto
	otherField.field = "cover"
	noFile, noFileType := buildMultipartBody(t, []multipartField{{"file", "photo.jpg"}}, nil)
	wrongField, wrongFieldType := buildMultipartBody(t, nil, &otherField)

	tests := []struct {
		name        string
		body        []byte
		contentType string
	}{
		{"file is a text field", noFile, noFileType},
		{"file under another field", wrongField, wrongFieldType},
		{"not a multipart form", []byte(`{}`), "application/json"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, stub := setupRecordingRouter(t)

			rec := doMultipartRequest(t, router, http.MethodPost, imageFileUploadPath, tt.body, tt.contentType)

			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Empty(t, stub.uploads)
		})
	}
}

func TestNewsImageFileUpload_SizeLimits(t *testing.T) {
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
			stub.pendingImage = &service.PendingImage{Key: imagePendingKey}
			photo := *uploadedPhoto
			photo.size = tt.size
			body, contentType := buildMultipartBody(t, nil, &photo)

			rec := doMultipartRequest(t, router, http.MethodPost, imageFileUploadPath, body, contentType)

			require.Equal(t, tt.code, rec.Code, rec.Body.String())
			require.Len(t, stub.uploads, tt.calls)
			if tt.calls > 0 {
				assert.Len(t, stub.uploadBodies[0], tt.size)
			}
		})
	}
}

func TestNewsImageFileUpload_MiddlewareBlocks_Returns401(t *testing.T) {
	block := func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) }
	stub := &recordingNewsService{}
	httpSrv, err := httptransport.New(httptransport.HTTPConfig{
		AllowedOrigins: []string{allowedOrigin},
	}, nil, handler.NewMediaAdminHandler(stub, block))
	require.NoError(t, err)
	body, contentType := buildMultipartBody(t, nil, uploadedPhoto)

	rec := doMultipartRequest(t, httpSrv.Handler(), http.MethodPost, imageFileUploadPath, body, contentType)

	require.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
	assert.Empty(t, stub.uploads)
}

// A slow connection outlives the server's timeouts, which this route has to extend.
func TestNewsImageFileUpload_AcceptsASlowBody(t *testing.T) {
	const serverTimeout = 300 * time.Millisecond

	router, stub := setupRecordingRouter(t)
	stub.pendingImage = &service.PendingImage{Key: imagePendingKey}
	server := httptest.NewUnstartedServer(router)
	server.Config.ReadTimeout = serverTimeout
	server.Config.WriteTimeout = serverTimeout
	server.Start()
	t.Cleanup(server.Close)

	body, contentType := buildMultipartBody(t, nil, uploadedPhoto)
	reader, writer := io.Pipe()
	t.Cleanup(func() { _ = reader.Close() })
	go func() {
		half := len(body) / 2
		_, err := io.Copy(writer, bytes.NewReader(body[:half]))
		if err == nil {
			time.Sleep(3 * serverTimeout)
			_, err = io.Copy(writer, bytes.NewReader(body[half:]))
		}
		writer.CloseWithError(err)
	}()

	req, err := http.NewRequest(http.MethodPost, server.URL+imageFileUploadPath, reader)
	require.NoError(t, err)
	req.Header.Set("Content-Type", contentType)
	req.ContentLength = int64(len(body))

	resp, err := server.Client().Do(req)

	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(answer))
	require.Len(t, stub.uploadBodies, 1)
	assert.Equal(t, uploadedPhoto.body, stub.uploadBodies[0])
}

// --- Photos added to the image archive ---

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
	emptyLink, emptyLinkType := buildMultipartBody(t, []multipartField{{"url", ""}}, nil)

	tests := []struct {
		name        string
		body        []byte
		contentType string
	}{
		{"only the credits", noFile, noFileType},
		{"an empty link", emptyLink, emptyLinkType},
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
	}, nil, handler.NewMediaAdminHandler(stub, block))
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

// --- Photos deleted from the image archive ---

func (s *recordingNewsService) DeleteArchiveImage(_ context.Context, url string) error {
	s.archiveDeletes = append(s.archiveDeletes, url)

	return s.archiveDeleteErr
}

// DeleteArchiveImage is not exercised through these doubles.
func (s *stubNewsVideoService) DeleteArchiveImage(_ context.Context, _ string) error {
	return nil
}

func (s *stubNewsImageService) DeleteArchiveImage(_ context.Context, _ string) error {
	return nil
}

const archiveDeleteURL = "https://cdn.example.com/archive/%D0%BA%D1%96%D1%82 a&b=1#2.webp"

func TestArchiveImageDelete_Returns200WithEmptyBody(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	rec := doRequest(t, router, http.MethodDelete, "/api/admin/images?url="+url.QueryEscape(archiveDeleteURL), "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Empty(t, rec.Body.String())
	assert.Equal(t, []string{archiveDeleteURL}, stub.archiveDeletes)
}

func TestArchiveImageDelete_ShowsServiceError(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	stub.archiveDeleteErr = errs.NewValidationError("url", "the photo link is required")

	rec := doRequest(t, router, http.MethodDelete, "/api/admin/images", "")

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Equal(t, []string{""}, stub.archiveDeletes)
}

func TestArchiveImageDelete_MiddlewareBlocks_Returns401(t *testing.T) {
	block := func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) }
	stub := &recordingNewsService{}
	httpSrv, err := httptransport.New(httptransport.HTTPConfig{
		AllowedOrigins: []string{allowedOrigin},
	}, nil, handler.NewMediaAdminHandler(stub, block))
	require.NoError(t, err)

	rec := doRequest(t, httpSrv.Handler(), http.MethodDelete,
		"/api/admin/images?url="+url.QueryEscape(archiveDeleteURL), "")

	require.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
	assert.Empty(t, stub.archiveDeletes)
}

// --- Photos added to the image archive by link ---

const archiveSourceLink = "https://elsewhere.example/photos/%D0%BA%D1%96%D1%82.jpg?size=large&v=2"

var archiveLinkFields = append([]multipartField{{"url", archiveSourceLink}}, archiveCredits...)

func TestArchiveImageUpload_ByLink_Returns201WithTheItem(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	stub.addedArchive = addedArchiveImage(false)
	body, contentType := buildMultipartBody(t, archiveLinkFields, nil)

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
		"stored_on": "cloud"
	}`, rec.Body.String())
	require.Len(t, stub.archiveUploads, 1)
	got := stub.archiveUploads[0]
	assert.Equal(t, archiveSourceLink, got.Link)
	assert.Equal(t, "Кіт на даху", got.Caption)
	assert.Equal(t, "Олена", got.Author)
	assert.Nil(t, got.File.Body)
}

func TestArchiveImageUpload_FileAndLink_TakesTheFile(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	stub.addedArchive = addedArchiveImage(false)
	body, contentType := buildMultipartBody(t, archiveLinkFields, uploadedPhoto)

	rec := doMultipartRequest(t, router, http.MethodPost, archiveUploadPath, body, contentType)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.archiveUploads, 1)
	assert.Empty(t, stub.archiveUploads[0].Link)
	assert.Equal(t, "photo.jpg", stub.archiveUploads[0].File.Filename)
	assert.Equal(t, uploadedPhoto.body, stub.archiveBodies[0])
}
