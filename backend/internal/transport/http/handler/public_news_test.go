package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/service"
	"github.com/maxaixs/mandat/backend/internal/testsupport"
	httptransport "github.com/maxaixs/mandat/backend/internal/transport/http"
	"github.com/maxaixs/mandat/backend/internal/transport/http/handler"
	"github.com/maxaixs/mandat/backend/internal/transport/http/middleware"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const publishedBody = `{"category":"Міжнародні новини","title":"Опублікована стаття",` +
	`"description":"Стислий опис","text":"Повний текст","status":"published",` +
	`"meta_description":"Опублікована стаття: головне","cover_url":"https://example.com/cover.jpg"}`

const publishedMainEventBody = `{"category":"Міжнародні новини","title":"Головна подія дня",` +
	`"description":"Стислий опис","text":"Повний текст","status":"published",` +
	`"meta_description":"Головна подія дня: головне","main_event":true,` +
	`"cover_url":"https://example.com/main-event.jpg"}`

const publishedSportBody = `{"category":"Спорт","title":"Спортивна стаття",` +
	`"description":"Стислий опис","text":"Повний текст","status":"published",` +
	`"meta_description":"Спортивна стаття: головне","cover_url":"https://example.com/sport.jpg"}`

const draftSportBody = `{"category":"Спорт","title":"Спортивна чернетка",` +
	`"description":"Стислий опис","text":"Повний текст"}`

type publicListPayload struct {
	Items []map[string]any `json:"items"`
	Page  int              `json:"page"`
	Limit int              `json:"limit"`
}

// setupPublicRouter assembles the admin and public news handlers over one router.
func setupPublicRouter(t *testing.T) (http.Handler, *testsupport.StubRepo) {
	t.Helper()
	repo := testsupport.NewStubRepo()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := service.NewNewsService(repo, logger, nil, nil, "", nil, nil, nil, nil)

	httpSrv, err := httptransport.New(httptransport.HTTPConfig{
		AllowedOrigins: []string{allowedOrigin},
	}, nil, handler.NewNewsHandler(svc), handler.NewPublicNewsHandler(svc))
	require.NoError(t, err)

	return httpSrv.Handler(), repo
}

func decodePublicList(t *testing.T, body []byte) publicListPayload {
	t.Helper()

	var payload publicListPayload
	require.NoError(t, json.Unmarshal(body, &payload))

	return payload
}

func TestPublicList_ReturnsOnlyPublishedArticles(t *testing.T) {
	router, _ := setupPublicRouter(t)
	createArticle(t, router, validBody) // draft
	publishedSlug := createArticle(t, router, publishedBody)

	rec := doRequest(t, router, http.MethodGet, "/api/news", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1)
	assert.Equal(t, publishedSlug, payload.Items[0]["slug"])
	assert.Equal(t, 1, payload.Page)
	assert.Equal(t, 20, payload.Limit)
}

func TestPublicList_ReturnsPublicFieldsOnly(t *testing.T) {
	router, _ := setupPublicRouter(t)
	slug := createArticle(t, router, publishedBody)

	rec := doRequest(t, router, http.MethodGet, "/api/news", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1)
	item := payload.Items[0]

	assert.Equal(t, slug, item["slug"])
	assert.Equal(t, "Міжнародні новини", item["category"])
	assert.Equal(t, "Опублікована стаття", item["title"])
	assert.Equal(t, "Стислий опис", item["description"])
	assert.Equal(t, "https://example.com/cover.jpg", item["cover_url"])
	assert.Equal(t, float64(0), item["views"])
	assert.NotEmpty(t, item["published_at"])
	assert.NotContains(t, item, "featured", "public payload must not expose featured")

	for _, field := range []string{"id", "text", "status", "language", "created_at", "updated_at"} {
		assert.NotContains(t, item, field, "public payload must not expose %q", field)
	}
}

func TestPublicList_ReturnsMainEvent(t *testing.T) {
	router, _ := setupPublicRouter(t)
	slug := createArticle(t, router, publishedMainEventBody)

	rec := doRequest(t, router, http.MethodGet, "/api/news", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1)
	assert.Equal(t, slug, payload.Items[0]["slug"])
	assert.Equal(t, true, payload.Items[0]["main_event"])
}

func TestPublicList_IgnoresStatusQuery(t *testing.T) {
	router, _ := setupPublicRouter(t)
	createArticle(t, router, validBody) // draft
	publishedSlug := createArticle(t, router, publishedBody)

	rec := doRequest(t, router, http.MethodGet, "/api/news?status=draft", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1, "the public list must ignore a client-supplied status filter")
	assert.Equal(t, publishedSlug, payload.Items[0]["slug"])
}

func TestPublicList_DraftOnlyReturnsEmptyList(t *testing.T) {
	router, _ := setupPublicRouter(t)
	createArticle(t, router, validBody)

	rec := doRequest(t, router, http.MethodGet, "/api/news", "")

	require.Equal(t, http.StatusOK, rec.Code)
	payload := decodePublicList(t, rec.Body.Bytes())
	require.NotNil(t, payload.Items, "an empty page must serialize as [] rather than null")
	assert.Empty(t, payload.Items)
}

func TestPublicList_InvalidPaginationReturns400(t *testing.T) {
	router, _ := setupPublicRouter(t)

	for _, query := range []string{"?page=abc", "?page=0", "?page=-1", "?limit=abc", "?limit=0", "?limit=-1"} {
		rec := doRequest(t, router, http.MethodGet, "/api/news"+query, "")

		require.Equal(t, http.StatusBadRequest, rec.Code, query)
		assert.Equal(t, "Invalid input", decodeError(t, rec.Body.Bytes()).Error.Message, query)
	}
}

func TestPublicList_ClampsLimit(t *testing.T) {
	router, _ := setupPublicRouter(t)

	rec := doRequest(t, router, http.MethodGet, "/api/news?limit=1000000", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	assert.Equal(t, 100, payload.Limit)
}

func TestPublicList_CategoryFilterReturnsOnlyMatchingPublishedArticles(t *testing.T) {
	router, _ := setupPublicRouter(t)
	sportSlug := createArticle(t, router, publishedSportBody)
	createArticle(t, router, publishedBody) // international
	createArticle(t, router, draftSportBody)

	rec := doRequest(t, router, http.MethodGet,
		"/api/news?category="+url.QueryEscape(string(models.CategoryInsides)), "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1, "only published articles of the requested category must be listed")
	assert.Equal(t, sportSlug, payload.Items[0]["slug"])
	assert.Equal(t, string(models.CategoryInsides), payload.Items[0]["category"])
}

func TestPublicList_CategoryFilterMatchesExactRubric(t *testing.T) {
	router, _ := setupPublicRouter(t)
	createArticle(t, router, publishedSportBody)
	internationalSlug := createArticle(t, router, publishedBody)

	rec := doRequest(t, router, http.MethodGet,
		"/api/news?category="+url.QueryEscape(string(models.CategoryAnalytics)), "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1)
	assert.Equal(t, internationalSlug, payload.Items[0]["slug"])
	assert.Equal(t, string(models.CategoryAnalytics), payload.Items[0]["category"])
}

func TestPublicList_NewCategoriesAreValidFilters(t *testing.T) {
	tests := []struct {
		name     string
		category string
	}{
		{"economics", "Економіка"},
		{"politics", "Політика"},
		{"regional", "Регіональні новини"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, repo := setupPublicRouter(t)
			storePublished(t, repo, "new-rubric-article", models.Category(tt.category), time.Now())

			rec := doRequest(t, router, http.MethodGet,
				"/api/news?category="+url.QueryEscape(tt.category), "")

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			payload := decodePublicList(t, rec.Body.Bytes())
			require.Len(t, payload.Items, 1, "a new rubric must pass validation and reach the repository")
			assert.Equal(t, tt.category, payload.Items[0]["category"])
		})
	}
}

func TestPublicList_WithoutCategoryRemainsUnfiltered(t *testing.T) {
	router, _ := setupPublicRouter(t)
	sportSlug := createArticle(t, router, publishedSportBody)
	internationalSlug := createArticle(t, router, publishedBody)
	createArticle(t, router, draftSportBody)

	rec := doRequest(t, router, http.MethodGet, "/api/news", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 2, "the general feed must keep returning every published article")

	slugs := map[string]bool{}
	for _, item := range payload.Items {
		slug, ok := item["slug"].(string)
		require.True(t, ok)
		slugs[slug] = true
	}
	assert.True(t, slugs[sportSlug])
	assert.True(t, slugs[internationalSlug])
}

func TestPublicList_UnknownCategoryReturns400(t *testing.T) {
	tests := []struct {
		name     string
		category string
	}{
		{"unknown rubric", "Фантастика"},
		{"lowercase sport", "спорт"},
		{"trailing space", "Спорт "},
		{"old investigation rubric", "Про нас"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, _ := setupPublicRouter(t)

			rec := doRequest(t, router, http.MethodGet,
				"/api/news?category="+url.QueryEscape(tt.category), "")

			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Equal(t, "Invalid input", decodeError(t, rec.Body.Bytes()).Error.Message)
		})
	}
}

// storePublished inserts a deterministic published article directly into the stub.
func storePublished(
	t *testing.T,
	repo *testsupport.StubRepo,
	slug string,
	category models.Category,
	publishedAt time.Time,
) {
	t.Helper()

	id := uuid.New()
	repo.Items[id] = &models.News{
		ID:          id,
		Slug:        slug,
		Category:    category,
		Title:       slug,
		Description: "Стислий опис",
		Text:        "Повний текст",
		Status:      models.StatusPublished,
		PublishedAt: &publishedAt,
		CreatedAt:   publishedAt,
		UpdatedAt:   publishedAt,
	}
}

func TestPublicList_CategoryFilterAppliesBeforePagination(t *testing.T) {
	router, repo := setupPublicRouter(t)
	base := time.Date(2026, time.October, 1, 12, 0, 0, 0, time.UTC)

	storePublished(t, repo, "sport-older", models.CategoryInsides, base)
	storePublished(t, repo, "international-newer", models.CategoryAnalytics, base.Add(time.Hour))

	unfiltered := doRequest(t, router, http.MethodGet, "/api/news?limit=1", "")
	require.Equal(t, http.StatusOK, unfiltered.Code, unfiltered.Body.String())
	unfilteredPayload := decodePublicList(t, unfiltered.Body.Bytes())
	require.Len(t, unfilteredPayload.Items, 1)
	assert.Equal(t, "international-newer", unfilteredPayload.Items[0]["slug"],
		"the newer unrelated article must lead the unfiltered first page")

	filtered := doRequest(t, router, http.MethodGet,
		"/api/news?limit=1&category="+url.QueryEscape(string(models.CategoryInsides)), "")
	require.Equal(t, http.StatusOK, filtered.Code, filtered.Body.String())
	filteredPayload := decodePublicList(t, filtered.Body.Bytes())
	require.Len(t, filteredPayload.Items, 1,
		"the older matching article must survive the first filtered page")
	assert.Equal(t, "sport-older", filteredPayload.Items[0]["slug"])
}

func TestPublicList_RepoFailureReturnsGeneric500(t *testing.T) {
	router, repo := setupPublicRouter(t)
	repo.ListPublishedErr = errors.New(`pq: relation "news" does not exist`)

	rec := doRequest(t, router, http.MethodGet, "/api/news", "")

	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	body := decodeError(t, rec.Body.Bytes())
	assert.Equal(t, http.StatusInternalServerError, body.Error.Status)
	assert.Equal(t, "Internal server error", body.Error.Message)
	assert.NotContains(t, rec.Body.String(), "relation",
		"the response must not leak repository details")
}

const publishedDetailBody = `{"category":"Міжнародні новини","title":"Опублікована стаття",` +
	`"description":"Стислий опис","text":"Перший абзац.\nДругий абзац.",` +
	`"status":"published","meta_description":"Опублікована стаття: деталі",` +
	`"cover_url":"https://example.com/cover.jpg"}`

// publicDetailFields is the exact field set of a public detail payload.
var publicDetailFields = []string{
	"slug", "category", "title", "description", "cover_url",
	"tab_title", "meta_description", "tags", "cover_caption", "cover_author",
	"main_event", "hero", "source", "source_url", "video", "images", "views", "published_at", "text", "lang",
}

// publicListFields is the exact field set of a public list item.
var publicListFields = []string{
	"slug", "category", "title", "description", "cover_url",
	"main_event", "hero", "views", "published_at", "lang",
}

func decodePublicDetail(t *testing.T, body []byte) map[string]any {
	t.Helper()

	var payload map[string]any
	require.NoError(t, json.Unmarshal(body, &payload))

	return payload
}

func TestPublicDetail_ReturnsPublishedArticle(t *testing.T) {
	router, _ := setupPublicRouter(t)
	slug := createArticle(t, router, publishedDetailBody)

	rec := doRequest(t, router, http.MethodGet, "/api/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	detail := decodePublicDetail(t, rec.Body.Bytes())

	assert.Equal(t, slug, detail["slug"])
	assert.Equal(t, "Міжнародні новини", detail["category"])
	assert.Equal(t, "Опублікована стаття", detail["title"])
	assert.Equal(t, "Стислий опис", detail["description"])
	assert.Equal(t, "https://example.com/cover.jpg", detail["cover_url"])
	assert.Equal(t, float64(0), detail["views"])
	assert.NotEmpty(t, detail["published_at"])
	assert.NotContains(t, detail, "featured", "public detail must not expose featured")
	assert.Equal(t, "<p>Перший абзац.<br>Другий абзац.</p>", detail["text"],
		"line breaks of a plain text must survive as markup")
	require.Contains(t, detail, "video", "an article without a video must expose a null video")
	assert.Nil(t, detail["video"])

	require.Len(t, detail, len(publicDetailFields), "unexpected fields in %v", detail)
	for _, field := range publicDetailFields {
		assert.Contains(t, detail, field)
	}
	for _, field := range []string{"id", "status", "language", "created_at", "updated_at"} {
		assert.NotContains(t, detail, field, "public detail must not expose %q", field)
	}
}

func TestPublicDetail_ReturnsMainEvent(t *testing.T) {
	router, _ := setupPublicRouter(t)
	slug := createArticle(t, router, publishedMainEventBody)

	rec := doRequest(t, router, http.MethodGet, "/api/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	detail := decodePublicDetail(t, rec.Body.Bytes())
	assert.Equal(t, slug, detail["slug"])
	assert.Equal(t, true, detail["main_event"])
}

func TestPublicDetail_DraftAndMissingReturn404(t *testing.T) {
	router, _ := setupPublicRouter(t)
	draftSlug := createArticle(t, router, validBody)

	draftRec := doRequest(t, router, http.MethodGet, "/api/news/"+draftSlug, "")
	missingRec := doRequest(t, router, http.MethodGet, "/api/news/missing-article", "")

	require.Equal(t, http.StatusNotFound, draftRec.Code, draftRec.Body.String())
	require.Equal(t, http.StatusNotFound, missingRec.Code, missingRec.Body.String())

	draftBody := decodeError(t, draftRec.Body.Bytes())
	assert.Equal(t, http.StatusNotFound, draftBody.Error.Status)
	assert.Equal(t, "News article not found", draftBody.Error.Message)

	assert.Equal(t, draftRec.Body.String(), missingRec.Body.String(),
		"a guessed draft slug must be indistinguishable from a missing article")
}

func TestPublicDetail_RepoFailureReturnsGeneric500(t *testing.T) {
	router, repo := setupPublicRouter(t)
	repo.GetErr = errors.New(`pq: relation "news" does not exist`)

	rec := doRequest(t, router, http.MethodGet, "/api/news/missing-article", "")

	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	body := decodeError(t, rec.Body.Bytes())
	assert.Equal(t, http.StatusInternalServerError, body.Error.Status)
	assert.Equal(t, "Internal server error", body.Error.Message)
	assert.NotContains(t, rec.Body.String(), "relation",
		"the response must not leak repository details")
}

// createAdminArticle stores an article through the admin API and returns the
// response body so callers can inspect the created record.
func createAdminArticle(
	t *testing.T,
	router http.Handler,
	category string,
	title string,
	status string,
) map[string]any {
	t.Helper()

	// Publishing needs an SEO description; each article gets its own, as they must differ.
	body := fmt.Sprintf(
		`{"category":%q,"title":%q,"text":"Повний текст","status":%q,"meta_description":%q}`,
		category, title, status, "Опис: "+title,
	)
	rec := doRequest(t, router, http.MethodPost, "/api/admin/news", body)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))

	return article
}

type adminListPayload struct {
	Items []map[string]any `json:"items"`
	Page  int              `json:"page"`
	Limit int              `json:"limit"`
}

func decodeAdminList(t *testing.T, body []byte) adminListPayload {
	t.Helper()

	var payload adminListPayload
	require.NoError(t, json.Unmarshal(body, &payload))

	return payload
}

func categoryQuery(category string) string {
	return "?category=" + url.QueryEscape(category)
}

func TestList_CategoryFilterReturnsOnlyMatchingArticles(t *testing.T) {
	router, _ := setupRouter(t)
	createAdminArticle(t, router, "Спорт", "Спортивна новина", "draft")
	createAdminArticle(t, router, "Економіка", "Звичайна новина", "draft")

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news"+categoryQuery("Спорт"), "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodeAdminList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1, "only the Sport article must be returned")
	assert.Equal(t, "Спорт", payload.Items[0]["category"])
	assert.Equal(t, "Спортивна новина", payload.Items[0]["title"])
}

func TestList_CombinedStatusAndCategoryFiltersBoth(t *testing.T) {
	router, _ := setupRouter(t)
	createAdminArticle(t, router, "Спорт", "Спортивна чернетка", "draft")
	createAdminArticle(t, router, "Спорт", "Спортивна опублікована", "published")
	createAdminArticle(t, router, "Економіка", "Звичайна опублікована", "published")

	query := "?status=published&category=" + url.QueryEscape("Спорт")
	rec := doRequest(t, router, http.MethodGet, "/api/admin/news"+query, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodeAdminList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1, "both the status and the category must be applied")
	assert.Equal(t, "Спортивна опублікована", payload.Items[0]["title"])
	assert.Equal(t, "Спорт", payload.Items[0]["category"])
	assert.Equal(t, "published", payload.Items[0]["status"])
}

func TestList_UnknownCategoryReturns400(t *testing.T) {
	router, _ := setupRouter(t)
	createAdminArticle(t, router, "Спорт", "Спортивна новина", "draft")

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news"+categoryQuery("Фантастика"), "")

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Equal(t, "Invalid input", decodeError(t, rec.Body.Bytes()).Error.Message)
}

// seedSearchNews inserts a deterministic article directly into the stub.
func seedSearchNews(
	t *testing.T,
	repo *testsupport.StubRepo,
	slug string,
	title string,
	category models.Category,
	status models.Status,
	publishedAt time.Time,
) {
	t.Helper()

	var published *time.Time
	if status == models.StatusPublished {
		published = &publishedAt
	}

	require.NoError(t, repo.Create(context.Background(), &models.News{
		ID:          uuid.New(),
		Slug:        slug,
		Category:    category,
		Title:       title,
		Description: "Стислий опис",
		Text:        "Повний текст",
		Status:      status,
		PublishedAt: published,
		CreatedAt:   publishedAt,
		UpdatedAt:   publishedAt,
	}))
}

// setupPublicRouterWithViewer mirrors the production wiring: the viewer
// middleware guards the detail route only, never the search route.
func setupPublicRouterWithViewer(t *testing.T) (http.Handler, *testsupport.StubRepo) {
	t.Helper()
	repo := testsupport.NewStubRepo()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := service.NewNewsService(repo, logger, nil, nil, "", nil, nil, nil, nil)

	httpSrv, err := httptransport.New(httptransport.HTTPConfig{
		AllowedOrigins: []string{allowedOrigin},
	}, nil, handler.NewNewsHandler(svc), handler.NewPublicNewsHandler(svc, middleware.EnsureViewer(false)))
	require.NoError(t, err)

	return httpSrv.Handler(), repo
}

func TestPublicSearch_RepoErrorMapsTo500(t *testing.T) {
	router, repo := setupPublicRouter(t)
	repo.SearchErr = errors.New("boom")

	rec := doRequest(t, router, http.MethodGet,
		"/api/news/search?q="+url.QueryEscape("тест"), "")

	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	payload := decodeError(t, rec.Body.Bytes())
	assert.Equal(t, http.StatusInternalServerError, payload.Error.Status)
	assert.Equal(t, "Internal server error", payload.Error.Message)
	assert.NotContains(t, rec.Body.String(), "boom",
		"the response must not leak repository details")
}

func TestPublicSearch_LimitClampedOverMax(t *testing.T) {
	router, repo := setupPublicRouter(t)
	seedSearchNews(t, repo, "search-limit", "Тестова стаття про ліміт",
		models.CategoryEconomics, models.StatusPublished, time.Now())

	rec := doRequest(t, router, http.MethodGet,
		"/api/news/search?q="+url.QueryEscape("тестова")+"&limit=99", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1, "the seeded article must match the query")
	assert.Equal(t, 20, payload.Limit, "a search limit above 20 must be clamped to 20")
	assert.Contains(t, rec.Body.String(), `"limit":20`,
		"the clamped limit must be visible in the JSON envelope")
	assert.Equal(t, 20, repo.LastSearchLimit, "the repository must receive the clamped limit")
}

func TestPublicSearch_SetsNoViewerCookie(t *testing.T) {
	router, repo := setupPublicRouterWithViewer(t)
	seedSearchNews(t, repo, "search-no-cookie", "Тестова стаття без cookie",
		models.CategoryEconomics, models.StatusPublished, time.Now())

	search := doRequest(t, router, http.MethodGet,
		"/api/news/search?q="+url.QueryEscape("тестова"), "")

	require.Equal(t, http.StatusOK, search.Code, search.Body.String())
	assert.Empty(t, search.Header().Values("Set-Cookie"),
		"live search must not hand out a mandat_viewer cookie")

	// Control request: proves the viewer middleware is wired in this router,
	// so the assertion above can actually catch a regression.
	detail := doRequest(t, router, http.MethodGet, "/api/news/search-no-cookie", "")
	require.Equal(t, http.StatusOK, detail.Code, detail.Body.String())
	assert.NotEmpty(t, detail.Header().Values("Set-Cookie"),
		"the detail route must keep receiving the viewer middleware")
}

func TestPublicSearch_ReturnsEnvelope(t *testing.T) {
	router, repo := setupPublicRouter(t)
	base := time.Date(2026, time.November, 3, 10, 0, 0, 0, time.UTC)

	seedSearchNews(t, repo, "search-older", "Перша пошукова стаття",
		models.CategoryEconomics, models.StatusPublished, base)
	seedSearchNews(t, repo, "search-newer", "Друга пошукова стаття",
		models.CategoryAnalytics, models.StatusPublished, base.Add(time.Hour))
	seedSearchNews(t, repo, "search-unrelated", "Зовсім інший матеріал",
		models.CategoryEconomics, models.StatusPublished, base.Add(2*time.Hour))

	rec := doRequest(t, router, http.MethodGet,
		"/api/news/search?q="+url.QueryEscape("пошукова"), "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())

	assert.Equal(t, 1, payload.Page)
	assert.Equal(t, 7, payload.Limit, "the search limit must default to 7")
	require.Len(t, payload.Items, 2, "only titles matching the query must be returned")

	slugs := map[string]bool{}
	for _, item := range payload.Items {
		slug, ok := item["slug"].(string)
		require.True(t, ok, "slug must be a string")
		title, ok := item["title"].(string)
		require.True(t, ok, "title must be a string")
		category, ok := item["category"].(string)
		require.True(t, ok, "category must be a string")

		assert.NotEmpty(t, slug)
		assert.NotEmpty(t, title)
		assert.NotEmpty(t, category)
		assert.NotContains(t, item, "text", "a search card must not expose the article body")

		slugs[slug] = true
	}
	assert.True(t, slugs["search-older"])
	assert.True(t, slugs["search-newer"])
	assert.False(t, slugs["search-unrelated"], "a non-matching title must not be returned")
}

func TestPublicSearch_EmptyQueryReturnsEmptyItems(t *testing.T) {
	router, repo := setupPublicRouter(t)
	seedSearchNews(t, repo, "search-published", "Пошукова стаття",
		models.CategoryEconomics, models.StatusPublished, time.Now())

	rec := doRequest(t, router, http.MethodGet, "/api/news/search?q=%20%20", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	require.NotNil(t, payload.Items, "an empty result must serialize as [] rather than null")
	assert.Empty(t, payload.Items, "a blank query must not return the whole feed")
	assert.Equal(t, 1, payload.Page)
	assert.Equal(t, 7, payload.Limit)
}

func TestPublicSearch_InvalidLimit400(t *testing.T) {
	tests := []struct {
		name  string
		limit string
	}{
		{"non numeric", "abc"},
		{"zero", "0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, _ := setupPublicRouter(t)

			rec := doRequest(t, router, http.MethodGet,
				"/api/news/search?q="+url.QueryEscape("пошук")+"&limit="+tt.limit, "")

			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Equal(t, "Invalid input", decodeError(t, rec.Body.Bytes()).Error.Message)
		})
	}
}

func TestPublicSearch_LongQuery400(t *testing.T) {
	router, _ := setupPublicRouter(t)

	rec := doRequest(t, router, http.MethodGet,
		"/api/news/search?q="+url.QueryEscape(strings.Repeat("а", 101)), "")

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Equal(t, "Invalid input", decodeError(t, rec.Body.Bytes()).Error.Message)
}

func TestPublicSearch_ExcludesDrafts(t *testing.T) {
	router, repo := setupPublicRouter(t)
	base := time.Date(2026, time.November, 3, 12, 0, 0, 0, time.UTC)

	seedSearchNews(t, repo, "search-published", "Опублікована пошукова стаття",
		models.CategoryEconomics, models.StatusPublished, base)
	seedSearchNews(t, repo, "search-draft", "Чернеткова пошукова стаття",
		models.CategoryEconomics, models.StatusDraft, base.Add(time.Hour))

	rec := doRequest(t, router, http.MethodGet,
		"/api/news/search?q="+url.QueryEscape("пошукова"), "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1, "drafts must never appear in search results")
	assert.Equal(t, "search-published", payload.Items[0]["slug"])
	assert.NotContains(t, rec.Body.String(), "search-draft")
}

func TestPublicSearch_SearchRouteBeatsSlug(t *testing.T) {
	router, repo := setupPublicRouter(t)
	seedSearchNews(t, repo, "search", "Пошукова стаття зі слагом search",
		models.CategoryEconomics, models.StatusPublished, time.Now())

	rec := doRequest(t, router, http.MethodGet,
		"/api/news/search?q="+url.QueryEscape("пошукова"), "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicDetail(t, rec.Body.Bytes())

	assert.Contains(t, payload, "items", "the static /search route must beat the /:slug detail route")
	assert.Contains(t, payload, "page")
	assert.Contains(t, payload, "limit")
	assert.NotContains(t, payload, "text",
		"the article detail payload must not be served for /api/news/search")
}

// --- Hero: the site-wide «Головна подія» flag in public list items and detail ---
// The public API exposes "hero" on both cards and the detail payload.

const publishedHeroBody = `{"category":"Міжнародні новини","title":"Головна подія дня",` +
	`"description":"Стислий опис","text":"Повний текст","status":"published",` +
	`"meta_description":"Головна подія дня: герой","hero":true,"cover_url":"https://example.com/hero.jpg"}`

func TestPublicList_ReturnsHero(t *testing.T) {
	router, _ := setupPublicRouter(t)
	slug := createArticle(t, router, publishedHeroBody)

	rec := doRequest(t, router, http.MethodGet, "/api/news", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1)
	assert.Equal(t, slug, payload.Items[0]["slug"])
	assert.Equal(t, true, payload.Items[0]["hero"])
}

func TestPublicList_ExposesExactFields(t *testing.T) {
	router, _ := setupPublicRouter(t)
	createArticle(t, router, publishedHeroBody)

	rec := doRequest(t, router, http.MethodGet, "/api/news", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1)
	require.Len(t, payload.Items[0], len(publicListFields), "unexpected fields in %v", payload.Items[0])
	for _, field := range publicListFields {
		assert.Contains(t, payload.Items[0], field)
	}
}

func TestPublicDetail_ReturnsHero(t *testing.T) {
	router, _ := setupPublicRouter(t)
	slug := createArticle(t, router, publishedHeroBody)

	rec := doRequest(t, router, http.MethodGet, "/api/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	detail := decodePublicDetail(t, rec.Body.Bytes())
	assert.Equal(t, slug, detail["slug"])
	assert.Equal(t, true, detail["hero"])
}

// --- Home feed: GET /api/news/home without "featured" ---
// The hero article is excluded; the newest main event of any category leads
// when it is not the hero pick, otherwise there is no lead. Other main events
// get no special place: the rest is newest first. Pagination mirrors /api/news
// (page/limit, has_more).

// storeHomePublished inserts a deterministic published article with an
// explicit category and home flags.
func storeHomePublished(
	t *testing.T,
	repo *testsupport.StubRepo,
	slug string,
	publishedAt time.Time,
	category models.Category,
	hero bool,
	mainEvent bool,
) {
	t.Helper()

	publishedAtCopy := publishedAt
	id := uuid.New()
	repo.Items[id] = &models.News{
		ID:          id,
		Slug:        slug,
		Category:    category,
		Title:       slug,
		Description: "Стислий опис",
		Text:        "Повний текст",
		Status:      models.StatusPublished,
		Hero:        hero,
		MainEvent:   mainEvent,
		PublishedAt: &publishedAtCopy,
		CreatedAt:   publishedAt,
		UpdatedAt:   publishedAt,
	}
}

func decodeHomeList(t *testing.T, body []byte) hasMoreListPayload {
	t.Helper()

	var payload hasMoreListPayload
	require.NoError(t, json.Unmarshal(body, &payload))

	return payload
}

func TestPublicHome_ReturnsEnvelopeWithoutHero(t *testing.T) {
	router, repo := setupPublicRouter(t)
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	storeHomePublished(t, repo, "home-hero", base, models.CategoryAnalytics, true, false)
	storeHomePublished(t, repo, "home-analytics-main", base.Add(time.Hour), models.CategoryAnalytics, false, true)
	storeHomePublished(t, repo, "home-older-regular", base.Add(2*time.Hour), models.CategoryEconomics, false, false)
	storeHomePublished(t, repo, "home-sport-main", base.Add(3*time.Hour), models.CategoryInsides, false, true)
	storeHomePublished(t, repo, "home-newest-regular", base.Add(4*time.Hour), models.CategoryEconomics, false, false)

	rec := doRequest(t, router, http.MethodGet, "/api/news/home", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodeHomeList(t, rec.Body.Bytes())
	assert.Equal(t, 1, payload.Page)
	assert.Equal(t, 20, payload.Limit)
	require.Len(t, payload.Items, 4, "the hero must be excluded from its own feed")
	assert.Equal(t, "home-sport-main", payload.Items[0]["slug"],
		"the newest main event must lead the home feed")
	assert.Equal(t, "home-newest-regular", payload.Items[1]["slug"])
	assert.Equal(t, "home-older-regular", payload.Items[2]["slug"])
	assert.Equal(t, "home-analytics-main", payload.Items[3]["slug"],
		"the other main event is a regular card ordered by date")
	assert.NotContains(t, rec.Body.String(), `"featured"`,
		"the home feed must not expose the removed featured flag")
	for _, item := range payload.Items {
		assert.NotContains(t, item, "featured")
		assert.NotEqual(t, "home-hero", item["slug"])
	}
}

func TestPublicHome_WithoutHeroNewestMainExcludedSecondLeads(t *testing.T) {
	router, repo := setupPublicRouter(t)
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	storeHomePublished(t, repo, "home-analytics-main", base.Add(2*time.Hour), models.CategoryAnalytics, false, true)
	storeHomePublished(t, repo, "home-sport-main", base.Add(3*time.Hour), models.CategoryInsides, false, true)
	storeHomePublished(t, repo, "home-regular", base.Add(4*time.Hour), models.CategoryEconomics, false, false)

	rec := doRequest(t, router, http.MethodGet, "/api/news/home", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodeHomeList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 2)
	assert.Equal(t, "home-analytics-main", payload.Items[0]["slug"],
		"without an assigned hero the newest main is the hero pick and is excluded: the second-newest main leads")
	assert.Equal(t, "home-regular", payload.Items[1]["slug"])
}

func TestPublicHome_InvalidPaginationReturns400(t *testing.T) {
	router, _ := setupPublicRouter(t)

	for _, query := range []string{"?page=abc", "?page=0", "?page=-1", "?limit=abc", "?limit=0", "?limit=-1"} {
		rec := doRequest(t, router, http.MethodGet, "/api/news/home"+query, "")

		require.Equal(t, http.StatusBadRequest, rec.Code, query)
		assert.Equal(t, "Invalid input", decodeError(t, rec.Body.Bytes()).Error.Message, query)
	}
}

func TestPublicHome_HasMoreReflectsNextPage(t *testing.T) {
	router, repo := setupPublicRouter(t)
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	for i := 1; i <= 3; i++ {
		storeHomePublished(t, repo, fmt.Sprintf("home-page-%02d", i),
			base.Add(time.Duration(i)*time.Hour), models.CategoryEconomics, false, false)
	}

	rec := doRequest(t, router, http.MethodGet, "/api/news/home?limit=2", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodeHomeList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 2, "the extra probe row must be trimmed from the response")
	assert.True(t, payload.HasMore, "three rows with limit 2 must report a next page")
	assert.Contains(t, rec.Body.String(), `"has_more":true`)
}

func TestPublicHome_HomeRouteBeatsSlug(t *testing.T) {
	router, repo := setupPublicRouter(t)
	storeHomePublished(t, repo, "home", time.Now(), models.CategoryEconomics, false, false)

	rec := doRequest(t, router, http.MethodGet, "/api/news/home", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"items"`,
		"the static /home route must beat the /:slug detail route")
	assert.Contains(t, rec.Body.String(), `"has_more"`)
	assert.NotContains(t, rec.Body.String(), `"text"`,
		"the article detail payload must not be served for /api/news/home")
}

// --- Hero: GET /api/news/hero without "featured" ---
// {"item": <card> | null}; service failures map through WriteError.

func TestPublicHero_ReturnsAssignedHero(t *testing.T) {
	router, repo := setupPublicRouter(t)
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	storeHomePublished(t, repo, "hero-assigned", base, models.CategoryAnalytics, true, false)
	storeHomePublished(t, repo, "hero-analytics-main", base.Add(time.Hour), models.CategoryAnalytics, false, true)
	storeHomePublished(t, repo, "hero-sport-main", base.Add(2*time.Hour), models.CategoryInsides, false, true)

	rec := doRequest(t, router, http.MethodGet, "/api/news/hero", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var payload map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	require.Contains(t, payload, "item")
	item, ok := payload["item"].(map[string]any)
	require.True(t, ok, "an assigned hero must be returned as an object, got %v", payload["item"])
	assert.Equal(t, "hero-assigned", item["slug"], "the assigned hero must win over any main event")
	assert.Equal(t, true, item["hero"])
	assert.NotContains(t, item, "featured", "the hero card must not expose featured")
	assert.NotContains(t, rec.Body.String(), `"featured"`)
}

func TestPublicHero_FallsBackToNewestMain(t *testing.T) {
	router, repo := setupPublicRouter(t)
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	storeHomePublished(t, repo, "hero-analytics-main", base, models.CategoryAnalytics, false, true)
	storeHomePublished(t, repo, "hero-sport-main", base.Add(time.Hour), models.CategoryInsides, false, true)
	storeHomePublished(t, repo, "hero-plain-newest", base.Add(2*time.Hour), models.CategoryEconomics, false, false)

	rec := doRequest(t, router, http.MethodGet, "/api/news/hero", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var payload map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	item, ok := payload["item"].(map[string]any)
	require.True(t, ok, "without an assigned hero the newest main event must be returned, got %v", payload["item"])
	assert.Equal(t, "hero-sport-main", item["slug"],
		"the newest main event of any category is the hero fallback")
}

func TestPublicHero_ReturnsNullWhenNone(t *testing.T) {
	router, repo := setupPublicRouter(t)
	storeHomePublished(t, repo, "hero-plain", time.Now(), models.CategoryEconomics, false, false)
	storeHomePublished(t, repo, "hero-plain-newer", time.Now(), models.CategoryInsides, false, false)

	rec := doRequest(t, router, http.MethodGet, "/api/news/hero", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var payload map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	require.Contains(t, payload, "item")
	assert.Nil(t, payload["item"], "no hero and no main events must return {\"item\": null}")
	assert.NotContains(t, rec.Body.String(), `"featured"`)
}

func TestPublicHero_HeroRouteBeatsSlug(t *testing.T) {
	router, repo := setupPublicRouter(t)
	storeHomePublished(t, repo, "hero", time.Now(), models.CategoryEconomics, false, false)

	rec := doRequest(t, router, http.MethodGet, "/api/news/hero", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), `"item"`,
		"the static /hero route must beat the /:slug detail route")
}

// homeHeroErrorService fails the new home/hero service calls for 503 mapping.
type homeHeroErrorService struct {
	homeErr error
	heroErr error
}

func (s *homeHeroErrorService) GetPublishedBySlug(
	_ context.Context,
	slug string,
	lang string,
) (*models.News, error) {
	return nil, errs.ErrNewsNotFound
}

func (s *homeHeroErrorService) ListPublished(
	_ context.Context,
	page int,
	limit int,
	category string,
	lang string,
) (*service.ListResult, error) {
	return &service.ListResult{Page: page, Limit: limit, Items: []*models.News{}}, nil
}

func (s *homeHeroErrorService) SearchPublished(
	_ context.Context,
	query string,
	lang string,
	limit int,
) (*service.ListResult, error) {
	return &service.ListResult{Page: 1, Limit: limit, Items: []*models.News{}}, nil
}

func (s *homeHeroErrorService) ListHomeFeed(
	_ context.Context,
	page int,
	limit int,
	lang string,
) (*service.ListResult, error) {
	if s.homeErr != nil {
		return nil, s.homeErr
	}

	return &service.ListResult{Page: page, Limit: limit, Items: []*models.News{}}, nil
}

func (s *homeHeroErrorService) GetHero(_ context.Context, _ string) (*models.News, error) {
	if s.heroErr != nil {
		return nil, s.heroErr
	}

	return nil, nil
}

func setupHomeHeroErrorRouter(t *testing.T, svc *homeHeroErrorService) http.Handler {
	t.Helper()

	httpSrv, err := httptransport.New(httptransport.HTTPConfig{
		AllowedOrigins: []string{allowedOrigin},
	}, nil, handler.NewPublicNewsHandler(svc))
	require.NoError(t, err)

	return httpSrv.Handler()
}

func TestPublicHome_ServiceErrorReturns503(t *testing.T) {
	router := setupHomeHeroErrorRouter(t, &homeHeroErrorService{homeErr: errs.ErrServiceUnavailable})

	rec := doRequest(t, router, http.MethodGet, "/api/news/home", "")

	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	assert.Equal(t, "Service unavailable", decodeError(t, rec.Body.Bytes()).Error.Message)
}

func TestPublicHero_ServiceErrorReturns503(t *testing.T) {
	router := setupHomeHeroErrorRouter(t, &homeHeroErrorService{heroErr: errs.ErrServiceUnavailable})

	rec := doRequest(t, router, http.MethodGet, "/api/news/hero", "")

	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	assert.Equal(t, "Service unavailable", decodeError(t, rec.Body.Bytes()).Error.Message)
}

// --- Featured removal: no "featured" key anywhere in public JSON ---

func TestPublicResponses_OmitFeatured(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{"list", "/api/news"},
		{"home", "/api/news/home"},
		{"hero", "/api/news/hero"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, _ := setupPublicRouter(t)
			createArticle(t, router, publishedBody)

			rec := doRequest(t, router, http.MethodGet, tt.path, "")

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.NotContains(t, rec.Body.String(), `"featured"`,
				"public %s must not expose the removed featured flag", tt.path)
		})
	}
}

func TestPublicDetail_OmitsFeatured(t *testing.T) {
	router, _ := setupPublicRouter(t)
	slug := createArticle(t, router, publishedDetailBody)

	rec := doRequest(t, router, http.MethodGet, "/api/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), `"featured"`,
		"public detail must not expose the removed featured flag")
	detail := decodePublicDetail(t, rec.Body.Bytes())
	assert.NotContains(t, detail, "featured")
}

// --- Language query ---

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
	svc := service.NewNewsService(repo, logger, nil, nil, "", nil, nil, nil, nil)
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
