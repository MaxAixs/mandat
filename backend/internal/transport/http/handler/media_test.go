package handler_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	httptransport "github.com/maxaixs/mandat/backend/internal/transport/http"
	"github.com/maxaixs/mandat/backend/internal/transport/http/handler"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Photos at /media ---

// stubMediaFiles answers Open with the scripted result and records the keys asked.
type stubMediaFiles struct {
	file     *models.MediaFile
	cloudURL string
	err      error
	keys     []string
}

func (s *stubMediaFiles) Open(_ context.Context, key string) (*models.MediaFile, string, error) {
	s.keys = append(s.keys, key)

	return s.file, s.cloudURL, s.err
}

func setupMediaRouter(t *testing.T, files *stubMediaFiles) http.Handler {
	t.Helper()

	httpSrv, err := httptransport.New(httptransport.HTTPConfig{
		AllowedOrigins: []string{allowedOrigin},
	}, nil, handler.NewMediaHandler(files))
	require.NoError(t, err)

	return httpSrv.Handler()
}

var keptPhoto = &models.MediaFile{
	Key:         "covers/kit-0a1b2c3d.jpg",
	ContentType: "image/jpeg",
	Data:        []byte{0xFF, 0xD8, 0xFF, 0xE0, 'J', 'F', 'I', 'F'},
}

func TestMedia_ServesKeptFile(t *testing.T) {
	files := &stubMediaFiles{file: keptPhoto}

	rec := doRequest(t, setupMediaRouter(t, files), http.MethodGet, "/media/"+keptPhoto.Key, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, []string{keptPhoto.Key}, files.keys)
	assert.Equal(t, "image/jpeg", rec.Header().Get("Content-Type"))
	assert.Equal(t, "public, max-age=300", rec.Header().Get("Cache-Control"))
	assert.Equal(t, keptPhoto.Data, rec.Body.Bytes())
}

func TestMedia_RedirectsToTheCloud(t *testing.T) {
	const cloudURL = "https://cdn.example.com/covers/kit-0a1b2c3d.jpg"
	files := &stubMediaFiles{cloudURL: cloudURL}

	rec := doRequest(t, setupMediaRouter(t, files), http.MethodGet, "/media/covers/kit-0a1b2c3d.jpg", "")

	require.Equal(t, http.StatusFound, rec.Code, rec.Body.String())
	assert.Equal(t, cloudURL, rec.Header().Get("Location"))
	assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"))
}

func TestMedia_Failures(t *testing.T) {
	tests := []struct {
		name string
		err  error
		code int
	}{
		{"refused key", errs.ErrObjectNotFound, http.StatusNotFound},
		{"storage failure", errors.New("dial tcp 10.0.0.5:5432: connection refused"), http.StatusServiceUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := &stubMediaFiles{err: tt.err}

			rec := doRequest(t, setupMediaRouter(t, files), http.MethodGet, "/media/covers/a.jpg", "")

			require.Equal(t, tt.code, rec.Code, rec.Body.String())
			assert.NotContains(t, rec.Body.String(), "10.0.0.5")
			assert.NotContains(t, rec.Header().Get("Cache-Control"), "max-age")
		})
	}
}

func TestMedia_HeadAnswersWithoutBody(t *testing.T) {
	server := httptest.NewServer(setupMediaRouter(t, &stubMediaFiles{file: keptPhoto}))
	t.Cleanup(server.Close)

	resp, err := server.Client().Head(server.URL + "/media/" + keptPhoto.Key)

	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "image/jpeg", resp.Header.Get("Content-Type"))
	assert.Equal(t, "public, max-age=300", resp.Header.Get("Cache-Control"))
	assert.Empty(t, body)
}

func TestMedia_ETag(t *testing.T) {
	get := func(t *testing.T, key string, ifNoneMatch string) *httptest.ResponseRecorder {
		t.Helper()
		file := *keptPhoto
		file.Key = key
		req := httptest.NewRequest(http.MethodGet, "/media/"+key, nil)
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		rec := httptest.NewRecorder()
		setupMediaRouter(t, &stubMediaFiles{file: &file}).ServeHTTP(rec, req)

		return rec
	}
	first := get(t, keptPhoto.Key, "")
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	etag := first.Header().Get("ETag")
	require.NotEmpty(t, etag)

	t.Run("the same for the same key", func(t *testing.T) {
		assert.Equal(t, etag, get(t, keptPhoto.Key, "").Header().Get("ETag"))
	})

	t.Run("another for another key", func(t *testing.T) {
		other := get(t, "covers/other-0a1b2c3d.jpg", "").Header().Get("ETag")

		assert.NotEmpty(t, other)
		assert.NotEqual(t, etag, other)
	})

	t.Run("a matching If-None-Match is answered without a body", func(t *testing.T) {
		rec := get(t, keptPhoto.Key, etag)

		assert.Equal(t, http.StatusNotModified, rec.Code)
		assert.Empty(t, rec.Body.Bytes())
	})

	t.Run("another If-None-Match gets the photo", func(t *testing.T) {
		rec := get(t, keptPhoto.Key, `"stale"`)

		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, keptPhoto.Data, rec.Body.Bytes())
	})
}
