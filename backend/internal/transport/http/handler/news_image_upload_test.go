package handler_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/maxaixs/mandat/backend/internal/service"
	httptransport "github.com/maxaixs/mandat/backend/internal/transport/http"
	"github.com/maxaixs/mandat/backend/internal/transport/http/handler"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
	}, nil, handler.NewNewsHandler(stub, block))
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
