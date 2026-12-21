package handler_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTabTitle_AdminJSONAndMultipartReachService(t *testing.T) {
	t.Run("JSON create", func(t *testing.T) {
		router, stub := setupRecordingRouter(t)

		rec := doRequest(t, router, http.MethodPost, "/api/admin/news",
			`{"category":"Економіка","title":"Стаття","text":"Текст","tab_title":"  Вкладка статті  "}`)

		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
		require.Len(t, stub.creates, 1)
		assert.Equal(t, "  Вкладка статті  ", stub.creates[0].TabTitle,
			"the handler maps tab_title onto the service input; trimming happens in the service")
	})

	t.Run("JSON update", func(t *testing.T) {
		router, stub := setupRecordingRouter(t)

		rec := doRequest(t, router, http.MethodPut, "/api/admin/news/"+r2ArticleSlug,
			`{"category":"Економіка","title":"Оновлена","text":"Текст","tab_title":"Нова вкладка"}`)

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Len(t, stub.updates, 1)
		assert.Equal(t, "Нова вкладка", stub.updates[0].TabTitle)
	})

	t.Run("multipart create", func(t *testing.T) {
		router, stub := setupRecordingRouter(t)
		body, contentType := buildMultipartBody(t, []multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Мультипарт стаття"},
			{name: "text", value: "Повний текст"},
			{name: "tab_title", value: "Мультипарт вкладка"},
		}, nil)

		rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
		require.Len(t, stub.creates, 1)
		assert.Equal(t, "Мультипарт вкладка", stub.creates[0].TabTitle)
	})

	t.Run("multipart update", func(t *testing.T) {
		router, stub := setupRecordingRouter(t)
		body, contentType := buildMultipartBody(t, []multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Оновлена мультипарт"},
			{name: "text", value: "Текст"},
			{name: "tab_title", value: "Оновлена вкладка"},
		}, nil)

		rec := doMultipartRequest(t, router, http.MethodPut, "/api/admin/news/"+r2ArticleSlug, body, contentType)

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Len(t, stub.updates, 1)
		assert.Equal(t, "Оновлена вкладка", stub.updates[0].TabTitle)
	})
}

func TestTabTitle_ResponsesExposeField(t *testing.T) {
	t.Run("admin create response", func(t *testing.T) {
		router, stub := setupRecordingRouter(t)

		rec := doRequest(t, router, http.MethodPost, "/api/admin/news",
			`{"category":"Економіка","title":"Стаття","text":"Текст","tab_title":"Вкладка"}`)

		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
		article := decodeAdminArticle(t, rec.Body.Bytes())
		assert.Equal(t, "Вкладка", article["tab_title"])
		require.Len(t, stub.creates, 1)
	})

	t.Run("admin detail and public detail expose stored tab title", func(t *testing.T) {
		router, repo := setupPublicRouter(t)
		slug := createArticle(t, router,
			`{"category":"Економіка","title":"Опублікована","text":"Текст","status":"published",`+
				`"meta_description":"Опис","tab_title":"  Вкладка з бази  "}`)

		for _, item := range repo.Items {
			if item.Slug == slug {
				assert.Equal(t, "Вкладка з бази", item.TabTitle, "the service trims the stored value")
			}
		}

		adminRec := doRequest(t, router, http.MethodGet, "/api/admin/news/"+slug, "")
		require.Equal(t, http.StatusOK, adminRec.Code, adminRec.Body.String())
		article := decodeAdminArticle(t, adminRec.Body.Bytes())
		assert.Equal(t, "Вкладка з бази", article["tab_title"])

		publicRec := doRequest(t, router, http.MethodGet, "/api/news/"+slug, "")
		require.Equal(t, http.StatusOK, publicRec.Code, publicRec.Body.String())
		detail := decodePublicDetail(t, publicRec.Body.Bytes())
		assert.Equal(t, "Вкладка з бази", detail["tab_title"])
	})

	t.Run("empty tab title is serialized as empty string", func(t *testing.T) {
		router, _ := setupRecordingRouter(t)

		rec := doRequest(t, router, http.MethodPost, "/api/admin/news",
			`{"category":"Економіка","title":"Стаття","text":"Текст"}`)

		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
		article := decodeAdminArticle(t, rec.Body.Bytes())
		require.Contains(t, article, "tab_title")
		assert.Equal(t, "", article["tab_title"])
	})
}

func TestTabTitle_TranslationRequestAndResponse(t *testing.T) {
	t.Run("save request maps tab_title", func(t *testing.T) {
		svc := newTranslationRecordingService()
		router := setupTranslationRouter(t, svc)

		rec := doRequest(t, router, http.MethodPut, "/api/admin/news/article/translations/ru",
			`{"title":"Переклад","tab_title":"  Вкладка перекладу  "}`)

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Equal(t, 1, svc.saveCalls)
		assert.Equal(t, "  Вкладка перекладу  ", svc.lastText.TabTitle)
	})

	t.Run("admin response exposes translation tab_title", func(t *testing.T) {
		svc := newTranslationRecordingService()
		translation := svc.article.Translations[models.LangRU]
		translation.TabTitle = "Вкладка перекладу"
		router := setupTranslationRouter(t, svc)

		rec := doRequest(t, router, http.MethodGet, "/api/admin/news/article", "")

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var payload map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
		translations, ok := payload["translations"].(map[string]any)
		require.True(t, ok)
		ru, ok := translations["ru"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "Вкладка перекладу", ru["tab_title"])
	})
}
