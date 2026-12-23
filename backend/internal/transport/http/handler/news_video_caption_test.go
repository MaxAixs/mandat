package handler_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/transport/http/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func decodeObject(t *testing.T, body []byte) map[string]any {
	t.Helper()

	var payload map[string]any
	require.NoError(t, json.Unmarshal(body, &payload))

	return payload
}

const captionBody = `{"category":"Економіка","title":"Відео стаття","text":"Текст",` +
	`"video_url":"https://youtu.be/dQw4w9WgXcQ","video_caption":"Підпис відео"}`

func TestNewsWrite_JSONForwardsVideoCaption(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	created := doRequest(t, router, http.MethodPost, "/api/admin/news", captionBody)
	updated := doRequest(t, router, http.MethodPut, "/api/admin/news/"+r2ArticleSlug, captionBody)

	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
	require.Len(t, stub.creates, 1)
	require.Len(t, stub.updates, 1)
	assert.Equal(t, "Підпис відео", stub.creates[0].VideoCaption)
	assert.Equal(t, "Підпис відео", stub.updates[0].VideoCaption)
}

func TestNewsWrite_MultipartForwardsVideoCaption(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Мультипарт відео"},
			{name: "text", value: "Повний текст"},
			{name: "video_url", value: "https://youtu.be/dQw4w9WgXcQ"},
			{name: "video_caption", value: "Підпис відео"},
		},
		nil,
	)

	created := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)
	updated := doMultipartRequest(t, router, http.MethodPut, "/api/admin/news/"+r2ArticleSlug, body, contentType)

	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())
	require.Len(t, stub.creates, 1)
	require.Len(t, stub.updates, 1)
	assert.Equal(t, "Підпис відео", stub.creates[0].VideoCaption)
	assert.Equal(t, "Підпис відео", stub.updates[0].VideoCaption)
}

func TestAdminNews_ResponseCarriesVideoCaption(t *testing.T) {
	router, _ := setupRouter(t)

	created := doRequest(t, router, http.MethodPost, "/api/admin/news", captionBody)
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	slug, ok := decodeObject(t, created.Body.Bytes())["slug"].(string)
	require.True(t, ok)
	fetched := doRequest(t, router, http.MethodGet, "/api/admin/news/"+slug, "")
	require.Equal(t, http.StatusOK, fetched.Code, fetched.Body.String())

	for _, payload := range []map[string]any{
		decodeObject(t, created.Body.Bytes()),
		decodeObject(t, fetched.Body.Bytes()),
	} {
		assert.Equal(t, "Підпис відео", payload["video_caption"])
		video, ok := payload["video"].(map[string]any)
		require.True(t, ok, "expected a video object, got %v", payload["video"])
		assert.Equal(t, "Підпис відео", video["caption"])
	}
}

func TestVideoToResponse_Caption(t *testing.T) {
	video := &models.Video{Kind: models.VideoKindFile, URL: "https://cdn.example.com/videos/a.mp4"}

	got := dto.VideoToResponse(video, "Підпис")

	require.NotNil(t, got)
	assert.Equal(t, "Підпис", got.Caption)
	assert.Nil(t, dto.VideoToResponse(nil, "Підпис"))
}

func TestPublicDetail_VideoCaption(t *testing.T) {
	tests := []struct {
		name    string
		video   *models.Video
		caption string
	}{
		{"uploaded", &models.Video{Kind: models.VideoKindFile, URL: "https://cdn.example.com/videos/a.mp4"}, "Підпис"},
		{"embed", &models.Video{Kind: models.VideoKindEmbed, URL: "https://player.vimeo.com/video/123456789"}, "Підпис"},
		{"empty caption", &models.Video{Kind: models.VideoKindEmbed, URL: "https://player.vimeo.com/video/123456789"}, ""},
		{"no video", nil, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, repo := setupPublicRouter(t)
			slug := createArticle(t, router, publishedBody)
			for _, item := range repo.Items {
				item.Video = tt.video
				item.VideoCaption = tt.caption
			}

			rec := doRequest(t, router, http.MethodGet, "/api/news/"+slug, "")

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			detail := decodePublicDetail(t, rec.Body.Bytes())
			require.Contains(t, detail, "video")
			if tt.video == nil {
				assert.Nil(t, detail["video"])

				return
			}
			video, ok := detail["video"].(map[string]any)
			require.True(t, ok, "expected a video object, got %v", detail["video"])
			require.Contains(t, video, "caption")
			assert.Equal(t, tt.caption, video["caption"])
		})
	}
}

func TestNewsText_IsReturnedSanitized(t *testing.T) {
	router, _ := setupPublicRouter(t)
	body := `{"category":"Економіка","title":"Розмітка","status":"published","meta_description":"Опис",` +
		`"cover_url":"https://example.com/c.jpg",` +
		`"text":"<h2>Розділ</h2><p onclick=\"x()\"><strong>Текст</strong></p><script>alert(1)</script>"}`
	const want = "<h2>Розділ</h2><p><strong>Текст</strong></p>"

	created := doRequest(t, router, http.MethodPost, "/api/admin/news", body)
	require.Equal(t, http.StatusCreated, created.Code, created.Body.String())
	admin := decodeObject(t, created.Body.Bytes())
	slug, ok := admin["slug"].(string)
	require.True(t, ok)
	public := doRequest(t, router, http.MethodGet, "/api/news/"+slug, "")
	require.Equal(t, http.StatusOK, public.Code, public.Body.String())

	assert.Equal(t, want, admin["text"])
	assert.Equal(t, want, decodePublicDetail(t, public.Body.Bytes())["text"])
}

func TestAdminTranslation_VideoCaptionRoundTrip(t *testing.T) {
	svc := newTranslationRecordingService()
	svc.article.VideoCaption = "Підпис оригіналу"
	svc.article.Translations[models.LangRU].VideoCaption = "Подпись"
	router := setupTranslationRouter(t, svc)

	rec := doRequest(t, router, http.MethodPut, "/api/admin/news/article/translations/ru",
		`{"title":"Заголовок","text":"<p>Текст</p>","video_caption":"Подпись"}`)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, "Подпись", svc.lastText.VideoCaption)
	assert.Equal(t, "<p>Текст</p>", svc.lastText.Text)
	payload := decodeObject(t, rec.Body.Bytes())
	assert.Equal(t, "Підпис оригіналу", payload["video_caption"])
	translations, ok := payload["translations"].(map[string]any)
	require.True(t, ok)
	ru, ok := translations["ru"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "Подпись", ru["video_caption"])
}
