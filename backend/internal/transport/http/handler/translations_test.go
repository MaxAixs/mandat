package handler_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/service"
	"github.com/maxaixs/mandat/backend/internal/testsupport"
	httptransport "github.com/maxaixs/mandat/backend/internal/transport/http"
	"github.com/maxaixs/mandat/backend/internal/transport/http/handler"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- A service double that records the language of every public call and the
// arguments of the two translation write endpoints. ---

type translationRecordingService struct {
	article   *models.News
	list      *service.ListResult
	publicErr error

	langs map[string]string

	saveCalls        int
	retranslateCalls int
	lastSlug         string
	lastLang         string
	lastText         models.TranslationText
	saveErr          error
	retranslateErr   error
}

var (
	_ handler.NewsService       = (*translationRecordingService)(nil)
	_ handler.PublicNewsService = (*translationRecordingService)(nil)
)

func newTranslationRecordingService() *translationRecordingService {
	now := time.Date(2026, time.December, 4, 10, 0, 0, 0, time.UTC)
	article := &models.News{
		ID:          uuid.New(),
		Slug:        "article",
		Category:    models.CategoryAnalytics,
		Title:       "Перекладений заголовок",
		Description: "Перекладений опис",
		Text:        "Перекладений текст",
		Language:    string(models.LangRU),
		Status:      models.StatusPublished,
		PublishedAt: &now,
		CreatedAt:   now,
		UpdatedAt:   now,
		Translations: map[models.Lang]*models.Translation{
			models.LangRU: {
				Lang:            models.LangRU,
				TranslationText: models.TranslationText{Title: "Перекладений заголовок", Description: "Перекладений опис", Text: "Перекладений текст"},
				Status:          models.TranslationDone,
				Manual:          true,
				Error:           "",
				UpdatedAt:       now,
			},
		},
	}
	svc := &translationRecordingService{
		article: article,
		langs:   map[string]string{},
	}
	svc.list = &service.ListResult{Items: []*models.News{article}, Page: 1, Limit: 20}

	return svc
}

func (s *translationRecordingService) record(name, lang string) {
	if s.langs == nil {
		s.langs = map[string]string{}
	}
	s.langs[name] = lang
}

func (s *translationRecordingService) GetPublishedBySlug(
	_ context.Context,
	_ string,
	lang string,
) (*models.News, error) {
	s.record("detail", lang)
	if s.publicErr != nil {
		return nil, s.publicErr
	}

	return s.article, nil
}

func (s *translationRecordingService) ListPublished(
	_ context.Context,
	page int,
	limit int,
	_ string,
	lang string,
) (*service.ListResult, error) {
	s.record("list", lang)
	if s.publicErr != nil {
		return nil, s.publicErr
	}

	return s.list, nil
}

func (s *translationRecordingService) ListHomeFeed(
	_ context.Context,
	page int,
	limit int,
	lang string,
) (*service.ListResult, error) {
	s.record("home", lang)
	if s.publicErr != nil {
		return nil, s.publicErr
	}

	return s.list, nil
}

func (s *translationRecordingService) GetHero(_ context.Context, lang string) (*models.News, error) {
	s.record("hero", lang)
	if s.publicErr != nil {
		return nil, s.publicErr
	}

	return s.article, nil
}

func (s *translationRecordingService) SearchPublished(
	_ context.Context,
	_ string,
	lang string,
	_ int,
) (*service.ListResult, error) {
	s.record("search", lang)
	if s.publicErr != nil {
		return nil, s.publicErr
	}

	return s.list, nil
}

func (s *translationRecordingService) PresignVideoUpload(
	_ context.Context,
	_ service.UploadRequest,
) (*service.PresignedUpload, error) {
	return nil, nil
}

func (s *translationRecordingService) PresignImageUpload(
	_ context.Context,
	_ service.UploadRequest,
) (*service.PresignedUpload, error) {
	return nil, nil
}

func (s *translationRecordingService) Create(_ context.Context, _ service.NewsInput) (*models.News, error) {
	return s.article, nil
}

func (s *translationRecordingService) GetBySlug(_ context.Context, _ string) (*models.News, error) {
	return s.article, nil
}

func (s *translationRecordingService) List(
	_ context.Context,
	page int,
	limit int,
	_ string,
	_ string,
) (*service.ListResult, error) {
	return s.list, nil
}

func (s *translationRecordingService) Update(
	_ context.Context,
	_ string,
	_ service.NewsInput,
) (*models.News, error) {
	return s.article, nil
}

func (s *translationRecordingService) Delete(_ context.Context, _ string) error { return nil }

func (s *translationRecordingService) SaveTranslation(
	_ context.Context,
	slug string,
	lang string,
	text models.TranslationText,
) (*models.News, error) {
	s.saveCalls++
	s.lastSlug = slug
	s.lastLang = lang
	s.lastText = text
	if s.saveErr != nil {
		return nil, s.saveErr
	}
	if text.Title == "" {
		return nil, errs.NewValidationError("title", "title is required")
	}

	return s.article, nil
}

func (s *translationRecordingService) Retranslate(
	_ context.Context,
	slug string,
	lang string,
) (*models.News, error) {
	s.retranslateCalls++
	s.lastSlug = slug
	s.lastLang = lang
	if s.retranslateErr != nil {
		return nil, s.retranslateErr
	}

	return s.article, nil
}

func setupTranslationRouter(
	t *testing.T,
	svc *translationRecordingService,
	middlewares ...gin.HandlerFunc,
) http.Handler {
	t.Helper()

	httpSrv, err := httptransport.New(httptransport.HTTPConfig{
		AllowedOrigins: []string{allowedOrigin},
	}, nil, handler.NewNewsHandler(svc, middlewares...), handler.NewPublicNewsHandler(svc))
	require.NoError(t, err)

	return httpSrv.Handler()
}

// --- Public endpoints: the lang query reaches the service and shapes the payload ---

func TestPublicNews_LangQueryReachesServiceOnEveryEndpoint(t *testing.T) {
	tests := []struct {
		name   string
		path   string
		method string
		record string
	}{
		{"list", "/api/news?lang=ru", http.MethodGet, "list"},
		{"home", "/api/news/home?lang=ru", http.MethodGet, "home"},
		{"hero", "/api/news/hero?lang=ru", http.MethodGet, "hero"},
		{"search", "/api/news/search?q=%D0%B7%D0%B0%D0%B3%D0%BE%D0%BB&lang=ru", http.MethodGet, "search"},
		{"detail", "/api/news/article?lang=ru", http.MethodGet, "detail"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newTranslationRecordingService()
			router := setupTranslationRouter(t, svc)

			rec := doRequest(t, router, tt.method, tt.path, "")

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.Equal(t, "ru", svc.langs[tt.record], "the lang query must reach the service")
			assert.Contains(t, rec.Body.String(), `"lang":"ru"`,
				"public payloads must report the language of the returned text")
		})
	}
}

func TestPublicNews_LangDefaultsToEmptyAndServiceAppliesUkrainian(t *testing.T) {
	svc := newTranslationRecordingService()
	router := setupTranslationRouter(t, svc)

	for _, path := range []string{"/api/news", "/api/news/home", "/api/news/hero", "/api/news/article"} {
		rec := doRequest(t, router, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	}

	for _, name := range []string{"list", "home", "hero", "detail"} {
		got, ok := svc.langs[name]
		require.True(t, ok, "%s must reach the service", name)
		assert.Empty(t, got, "omitting lang passes an empty string; the service defaults it to uk")
	}
}

func TestPublicNews_InvalidLangReturnsBadRequest(t *testing.T) {
	repo := testsupport.NewStubRepo()
	now := time.Now().UTC()
	id := uuid.New()
	repo.Items[id] = &models.News{
		ID: id, Slug: "article", Category: models.CategoryAnalytics,
		Title: "Стаття", Text: "Текст", Language: string(models.LangUA),
		Status: models.StatusPublished, PublishedAt: &now, CreatedAt: now, UpdatedAt: now,
	}
	logger := newDiscardLogger()
	svc := service.NewNewsService(repo, logger, nil, nil, "", nil, nil, nil)
	httpSrv, err := httptransport.New(httptransport.HTTPConfig{
		AllowedOrigins: []string{allowedOrigin},
	}, nil, handler.NewPublicNewsHandler(svc))
	require.NoError(t, err)
	router := httpSrv.Handler()

	for _, path := range []string{
		"/api/news?lang=de",
		"/api/news/home?lang=de",
		"/api/news/hero?lang=de",
		"/api/news/search?q=%D1%81%D1%82%D0%B0%D1%82%D1%82%D1%8F&lang=de",
		"/api/news/article?lang=de",
	} {
		rec := doRequest(t, router, http.MethodGet, path, "")
		assert.Equal(t, http.StatusBadRequest, rec.Code, "%s must reject an unknown language: %s", path, rec.Body.String())
	}
}

// --- Admin endpoints: translation read and write ---

func TestAdminNews_DetailExposesTranslations(t *testing.T) {
	svc := newTranslationRecordingService()
	router := setupTranslationRouter(t, svc)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news/article", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var payload map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	translations, ok := payload["translations"].(map[string]any)
	require.True(t, ok, "the detail payload must carry a translations object, got %v", payload["translations"])
	ru, ok := translations["ru"].(map[string]any)
	require.True(t, ok, "the ru translation must be present")
	assert.Equal(t, "Перекладений заголовок", ru["title"])
	assert.Equal(t, "Перекладений опис", ru["description"])
	assert.Equal(t, "Перекладений текст", ru["text"])
	assert.Equal(t, string(models.TranslationDone), ru["status"])
	assert.Equal(t, true, ru["manual"])
	assert.Contains(t, ru, "error")
	assert.NotEmpty(t, ru["updated_at"])
}

func TestAdminNews_ListExposesTranslations(t *testing.T) {
	svc := newTranslationRecordingService()
	router := setupTranslationRouter(t, svc)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodeHasMoreList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1)
	translations, ok := payload.Items[0]["translations"].(map[string]any)
	require.True(t, ok, "list items must carry a translations object, got %v", payload.Items[0]["translations"])
	assert.Contains(t, translations, "ru")
}

func TestAdminNews_EmptyTranslationsAreAnObject(t *testing.T) {
	svc := newTranslationRecordingService()
	svc.article.Translations = nil
	svc.list.Items = []*models.News{svc.article}
	router := setupTranslationRouter(t, svc)

	for _, path := range []string{"/api/admin/news/article", "/api/admin/news"} {
		rec := doRequest(t, router, http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var raw map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &raw))
		if path == "/api/admin/news" {
			items := raw["items"].([]any)
			require.Len(t, items, 1)
			raw = items[0].(map[string]any)
		}
		translations, ok := raw["translations"].(map[string]any)
		require.True(t, ok, "%s must expose {} instead of null, got %v", path, raw["translations"])
		assert.Empty(t, translations)
	}
}

func TestAdminNews_SaveTranslation_ReturnsArticlePayload(t *testing.T) {
	svc := newTranslationRecordingService()
	router := setupTranslationRouter(t, svc)
	body := `{"title":"Новий заголовок","description":"Новий опис","text":"Новий текст"}`

	rec := doRequest(t, router, http.MethodPut, "/api/admin/news/article/translations/ru", body)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, 1, svc.saveCalls)
	assert.Equal(t, "article", svc.lastSlug)
	assert.Equal(t, "ru", svc.lastLang)
	assert.Equal(t, models.TranslationText{
		Title: "Новий заголовок", Description: "Новий опис", Text: "Новий текст",
	}, svc.lastText)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	assert.Equal(t, "article", payload["slug"])
	assert.Contains(t, payload, "translations")
}

func TestAdminNews_SaveTranslation_MissingTitleReturnsBadRequest(t *testing.T) {
	svc := newTranslationRecordingService()
	router := setupTranslationRouter(t, svc)

	rec := doRequest(t, router, http.MethodPut, "/api/admin/news/article/translations/ru", `{"text":"Текст"}`)

	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
}

func TestAdminNews_SaveTranslation_NotFoundReturns404(t *testing.T) {
	svc := newTranslationRecordingService()
	svc.saveErr = errs.ErrNewsNotFound
	router := setupTranslationRouter(t, svc)

	rec := doRequest(t, router, http.MethodPut, "/api/admin/news/missing/translations/ru", `{"title":"Заголовок"}`)

	assert.Equal(t, http.StatusNotFound, rec.Code, rec.Body.String())
}

func TestAdminNews_Retranslate_ReturnsArticlePayload(t *testing.T) {
	svc := newTranslationRecordingService()
	router := setupTranslationRouter(t, svc)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news/article/translations/ru/retranslate", `{}`)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, 1, svc.retranslateCalls)
	assert.Equal(t, "article", svc.lastSlug)
	assert.Equal(t, "ru", svc.lastLang)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	assert.Equal(t, "article", payload["slug"])
	assert.Contains(t, payload, "translations")
}

func TestAdminNews_TranslationRoutesRequireAuth(t *testing.T) {
	block := func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) }
	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"save", http.MethodPut, "/api/admin/news/article/translations/ru", `{"title":"Заголовок"}`},
		{"retranslate", http.MethodPost, "/api/admin/news/article/translations/ru/retranslate", `{}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newTranslationRecordingService()
			router := setupTranslationRouter(t, svc, block)

			rec := doRequest(t, router, tt.method, tt.path, tt.body)

			require.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
			assert.Zero(t, svc.saveCalls, "an unauthorized request must not reach the service")
			assert.Zero(t, svc.retranslateCalls, "an unauthorized request must not reach the service")
		})
	}
}

// newDiscardLogger keeps the real service quiet in the invalid-language test.
func newDiscardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
