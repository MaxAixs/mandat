package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/service"
	"github.com/maxaixs/mandat/backend/internal/testsupport"
	httptransport "github.com/maxaixs/mandat/backend/internal/transport/http"
	"github.com/maxaixs/mandat/backend/internal/transport/http/dto"
	"github.com/maxaixs/mandat/backend/internal/transport/http/handler"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Shared fakes and helpers: stub NewsService, router setup, request/decoding helpers ---
const allowedOrigin = "http://localhost:5173"

// newStorelessNewsService builds the real service over repo without media storage.
func newStorelessNewsService(repo *testsupport.StubRepo, logger *slog.Logger) *service.NewsService {
	return service.NewNewsService(repo, logger, service.NewMediaService(repo, logger, nil, "", nil, nil), nil, nil)
}

func setupRouter(t *testing.T) (http.Handler, *testsupport.StubRepo) {
	t.Helper()
	repo := testsupport.NewStubRepo()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := newStorelessNewsService(repo, logger)

	httpSrv, err := httptransport.New(httptransport.HTTPConfig{
		AllowedOrigins: []string{allowedOrigin},
	}, nil, handler.NewNewsHandler(svc))
	require.NoError(t, err)
	return httpSrv.Handler(), repo
}

// createArticle posts body and returns the slug of the created article.
func createArticle(t *testing.T, router http.Handler, body string) string {
	t.Helper()

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news", body)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))

	slug, ok := article["slug"].(string)
	require.True(t, ok, "slug must be a string")

	return slug
}

type errorBody struct {
	Error struct {
		Status  int    `json:"status"`
		Message string `json:"message"`
	} `json:"error"`
}

func decodeError(t *testing.T, body []byte) errorBody {
	t.Helper()
	var parsed errorBody
	require.NoError(t, json.Unmarshal(body, &parsed))
	return parsed
}

func doRequest(t *testing.T, router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

const validBody = `{"category":"Економіка","title":"Уряд схвалив новий бюджет","text":"Повний текст"}`

const mainEventBody = `{"category":"Економіка","title":"Головна подія дня","text":"Повний текст","main_event":true}`

// hasMoreListPayload decodes a paginated list envelope including has_more.
type hasMoreListPayload struct {
	Items   []map[string]any `json:"items"`
	Page    int              `json:"page"`
	Limit   int              `json:"limit"`
	HasMore bool             `json:"has_more"`
}

func decodeHasMoreList(t *testing.T, body []byte) hasMoreListPayload {
	t.Helper()

	var payload hasMoreListPayload
	require.NoError(t, json.Unmarshal(body, &payload))

	return payload
}

// seedAdminArticles creates n articles with distinct titles through the admin API.
func seedAdminArticles(t *testing.T, router http.Handler, n int) {
	t.Helper()

	for i := 0; i < n; i++ {
		// Digits leave the derived slug, so each article names its own link.
		body := fmt.Sprintf(
			`{"category":"Економіка","title":"Стаття номер %d","text":"Повний текст","slug":"stattia-%c"}`,
			i+1, 'a'+i,
		)
		rec := doRequest(t, router, http.MethodPost, "/api/admin/news", body)
		require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	}
}

// archiveCall is one ListArchiveImages call of the recording stub.
type archiveCall struct {
	page  int
	limit int
	query string
}

// r2ArticleSlug is the slug the recording stub returns for every write.
const r2ArticleSlug = "multipart-article"

// recordingNewsService is a NewsService double that records the inputs it
// receives, including the raw bytes of an uploaded cover.
type recordingNewsService struct {
	creates     []service.NewsInput
	updates     []service.NewsInput
	createCalls int
	updateCalls int
	coverBodies [][]byte
	createErr   error

	archiveCalls  []archiveCall
	archiveResult *service.ArchiveImagesResult
	archiveErr    error

	// seoChecks holds title, SEO description, edited slug and requested slug per CheckSEO call.
	seoChecks [][4]string
	seoResult models.SEODuplicates

	videoCalls           int
	videoLastContentType string
	videoLastSize        int64
	videoUpload          *service.PresignedUpload
	videoErr             error

	imageCalls           int
	imageLastContentType string
	imageLastSize        int64
	imageUpload          *service.PresignedUpload
	imageErr             error

	// uploads and uploadBodies record the files sent through the server.
	uploads      []service.CoverUpload
	uploadBodies [][]byte
	pendingImage *service.PendingImage
	uploadErr    error

	// archiveUploads and archiveBodies record the photos added to the archive.
	archiveUploads []service.ArchiveUpload
	archiveBodies  [][]byte
	addedArchive   *service.AddedArchiveImage

	// archiveDeletes records the URLs asked to be deleted from the archive.
	archiveDeletes   []string
	archiveDeleteErr error
}

var _ handler.NewsService = (*recordingNewsService)(nil)

// Create records the input and returns createErr when it is set, which lets a
// test mimic the service-side validation that now owns required fields.
func (s *recordingNewsService) Create(_ context.Context, input service.NewsInput) (*models.News, error) {
	s.createCalls++
	s.creates = append(s.creates, input)

	if s.createErr != nil {
		return nil, s.createErr
	}

	s.recordCover(input)

	return r2Article(input), nil
}

// Update records the input and returns a deterministic article.
func (s *recordingNewsService) Update(_ context.Context, slug string, input service.NewsInput) (*models.News, error) {
	s.updateCalls++
	s.updates = append(s.updates, input)
	s.recordCover(input)

	return r2Article(input), nil
}

// GetBySlug is not exercised by these tests.
func (s *recordingNewsService) GetBySlug(_ context.Context, slug string) (*models.News, error) {
	news := r2Article(service.NewsInput{})
	news.Slug = slug

	return news, nil
}

// List is not exercised by these tests.
func (s *recordingNewsService) List(
	_ context.Context,
	page int,
	limit int,
	status string,
	category string,
) (*service.ListResult, error) {
	return &service.ListResult{Page: page, Limit: limit}, nil
}

// Delete is not exercised by these tests.
func (s *recordingNewsService) Delete(_ context.Context, slug string) error {
	return nil
}

// ListArchiveImages records the page, limit and query and returns archiveResult.
func (s *recordingNewsService) ListArchiveImages(
	_ context.Context,
	page int,
	limit int,
	query string,
) (*service.ArchiveImagesResult, error) {
	s.archiveCalls = append(s.archiveCalls, archiveCall{page: page, limit: limit, query: query})
	if s.archiveErr != nil {
		return nil, s.archiveErr
	}

	return s.archiveResult, nil
}

// CheckSEO records the slugs it is asked about and returns seoResult.
func (s *recordingNewsService) CheckSEO(
	_ context.Context,
	title string,
	metaDescription string,
	slug string,
	newSlug string,
) (models.SEODuplicates, error) {
	s.seoChecks = append(s.seoChecks, [4]string{title, metaDescription, slug, newSlug})

	return s.seoResult, nil
}

// SaveTranslation is not exercised by these tests.
func (s *recordingNewsService) SaveTranslation(
	_ context.Context,
	slug string,
	lang string,
	text models.TranslationText,
) (*models.News, error) {
	return r2Article(service.NewsInput{}), nil
}

// Retranslate is not exercised by these tests.
func (s *recordingNewsService) Retranslate(_ context.Context, slug string, lang string) (*models.News, error) {
	return r2Article(service.NewsInput{}), nil
}

// PresignVideoUpload records the request and returns the scripted result.
func (s *recordingNewsService) PresignVideoUpload(
	_ context.Context,
	req service.UploadRequest,
) (*service.PresignedUpload, error) {
	s.videoCalls++
	s.videoLastContentType = req.ContentType
	s.videoLastSize = req.Size
	if s.videoErr != nil {
		return nil, s.videoErr
	}

	return s.videoUpload, nil
}

// PresignImageUpload records the request and returns the scripted result.
func (s *recordingNewsService) PresignImageUpload(
	_ context.Context,
	req service.UploadRequest,
) (*service.PresignedUpload, error) {
	s.imageCalls++
	s.imageLastContentType = req.ContentType
	s.imageLastSize = req.Size
	if s.imageErr != nil {
		return nil, s.imageErr
	}

	return s.imageUpload, nil
}

// UploadImage records the file with its bytes and returns the scripted result.
func (s *recordingNewsService) UploadImage(
	_ context.Context,
	upload service.CoverUpload,
) (*service.PendingImage, error) {
	body, err := io.ReadAll(upload.Body)
	if err != nil {
		return nil, err
	}
	s.uploads = append(s.uploads, upload)
	s.uploadBodies = append(s.uploadBodies, body)
	if s.uploadErr != nil {
		return nil, s.uploadErr
	}

	return s.pendingImage, nil
}

// AddArchiveImage records the upload with its bytes and returns addedArchive.
func (s *recordingNewsService) AddArchiveImage(
	_ context.Context,
	upload service.ArchiveUpload,
) (*service.AddedArchiveImage, error) {
	// A photo added by link carries no file.
	var body []byte
	if upload.File.Body != nil {
		var err error
		if body, err = io.ReadAll(upload.File.Body); err != nil {
			return nil, err
		}
	}
	s.archiveUploads = append(s.archiveUploads, upload)
	s.archiveBodies = append(s.archiveBodies, body)

	return s.addedArchive, nil
}

// recordCover drains and stores the cover body, if any.
func (s *recordingNewsService) recordCover(input service.NewsInput) {
	if input.Cover == nil || input.Cover.Body == nil {
		s.coverBodies = append(s.coverBodies, nil)

		return
	}

	body, _ := io.ReadAll(input.Cover.Body)
	s.coverBodies = append(s.coverBodies, body)
}

// r2Article builds a minimal article for the response payload.
func r2Article(input service.NewsInput) *models.News {
	now := time.Now().UTC()

	images := make([]models.Photo, 0, len(input.Images))
	for _, image := range input.Images {
		images = append(images, models.Photo{URL: image.URL, Caption: image.Caption, Author: image.Author})
	}

	return &models.News{
		ID:              uuid.New(),
		Slug:            r2ArticleSlug,
		Category:        input.Category,
		Title:           input.Title,
		TabTitle:        input.TabTitle,
		Description:     input.Description,
		MetaDescription: input.MetaDescription,
		Tags:            input.Tags,
		Text:            input.Text,
		Language:        input.Language,
		Status:          models.StatusDraft,
		MainEvent:       input.MainEvent,
		Media: models.Media{
			Cover:  models.Photo{URL: input.CoverURL, Caption: input.CoverCaption, Author: input.CoverAuthor},
			Images: images,
		},
		Source:    input.Source,
		SourceURL: input.SourceURL,
		Author:    input.Author,
		PublishAt: input.PublishAt,
		CreatedAt: now,
		UpdatedAt: now,
	}
}

// setupRecordingRouter assembles the admin routes over the recording stub.
func setupRecordingRouter(t *testing.T) (http.Handler, *recordingNewsService) {
	t.Helper()
	stub := &recordingNewsService{}

	httpSrv, err := httptransport.New(httptransport.HTTPConfig{
		AllowedOrigins: []string{allowedOrigin},
	}, nil, handler.NewNewsHandler(stub), handler.NewMediaAdminHandler(stub))
	require.NoError(t, err)

	return httpSrv.Handler(), stub
}

// multipartField is one text field of a multipart form.
type multipartField struct {
	name  string
	value string
}

// multipartFile is one file part of a multipart form. When size is positive
// the part is filled with size repeated bytes instead of body.
type multipartFile struct {
	field       string
	filename    string
	contentType string
	body        []byte
	size        int
}

// buildMultipartBody builds a multipart body and its Content-Type header.
func buildMultipartBody(
	t *testing.T,
	fields []multipartField,
	file *multipartFile,
) ([]byte, string) {
	t.Helper()

	var buf bytes.Buffer

	writer := multipart.NewWriter(&buf)
	for _, field := range fields {
		require.NoError(t, writer.WriteField(field.name, field.value))
	}

	if file != nil {
		header := textproto.MIMEHeader{}
		header.Set(
			"Content-Disposition",
			fmt.Sprintf(`form-data; name=%q; filename=%q`, file.field, file.filename),
		)
		header.Set("Content-Type", file.contentType)

		part, err := writer.CreatePart(header)
		require.NoError(t, err)

		if file.size > 0 {
			require.NoError(t, writeRepeated(part, file.size))
		} else {
			_, err = part.Write(file.body)
			require.NoError(t, err)
		}
	}

	require.NoError(t, writer.Close())

	return buf.Bytes(), writer.FormDataContentType()
}

// writeRepeated writes size bytes of "a" without allocating one large slice.
func writeRepeated(w io.Writer, size int) error {
	const chunkSize = 64 << 10

	chunk := bytes.Repeat([]byte("a"), chunkSize)
	for written := 0; written < size; written += chunkSize {
		n := chunkSize
		if remaining := size - written; remaining < n {
			n = remaining
		}
		if _, err := w.Write(chunk[:n]); err != nil {
			return err
		}
	}

	return nil
}

// doMultipartRequest sends body as a multipart request.
func doMultipartRequest(
	t *testing.T,
	router http.Handler,
	method string,
	path string,
	body []byte,
	contentType string,
) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", contentType)

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	return rec
}

// stubNewsVideoService is a NewsService double recording the presign inputs.
// It implements the unified handler.NewsService: CRUD methods are inert,
// the two presign methods record the request and return scripted results.
type stubNewsVideoService struct {
	calls           int
	lastContentType string
	lastSize        int64
	upload          *service.PresignedUpload
	err             error

	imageCalls           int
	imageLastContentType string
	imageLastSize        int64
	imageUpload          *service.PresignedUpload
	imageErr             error
}

var _ handler.NewsService = (*stubNewsVideoService)(nil)

func (s *stubNewsVideoService) Create(
	_ context.Context,
	input service.NewsInput,
) (*models.News, error) {
	return r2Article(input), nil
}

func (s *stubNewsVideoService) GetBySlug(_ context.Context, slug string) (*models.News, error) {
	news := r2Article(service.NewsInput{})
	news.Slug = slug

	return news, nil
}

func (s *stubNewsVideoService) List(
	_ context.Context,
	page int,
	limit int,
	_ string,
	_ string,
) (*service.ListResult, error) {
	return &service.ListResult{Page: page, Limit: limit}, nil
}

func (s *stubNewsVideoService) Update(
	_ context.Context,
	slug string,
	input service.NewsInput,
) (*models.News, error) {
	news := r2Article(input)
	news.Slug = slug

	return news, nil
}

// UploadImage is not exercised by these tests.
func (s *stubNewsVideoService) UploadImage(_ context.Context, _ service.CoverUpload) (*service.PendingImage, error) {
	return &service.PendingImage{}, nil
}

// ListArchiveImages is not exercised by these tests.
func (s *stubNewsVideoService) ListArchiveImages(_ context.Context, _ int, _ int, _ string) (*service.ArchiveImagesResult, error) {
	return &service.ArchiveImagesResult{}, nil
}

// CheckSEO is not exercised by these tests.
func (s *stubNewsVideoService) CheckSEO(_ context.Context, _ string, _ string, _ string, _ string) (models.SEODuplicates, error) {
	return models.SEODuplicates{}, nil
}

func (s *stubNewsVideoService) Delete(_ context.Context, _ string) error {
	return nil
}

func (s *stubNewsVideoService) SaveTranslation(
	_ context.Context,
	_ string,
	_ string,
	_ models.TranslationText,
) (*models.News, error) {
	return r2Article(service.NewsInput{}), nil
}

func (s *stubNewsVideoService) Retranslate(_ context.Context, _ string, _ string) (*models.News, error) {
	return r2Article(service.NewsInput{}), nil
}

func (s *stubNewsVideoService) PresignVideoUpload(
	_ context.Context,
	req service.UploadRequest,
) (*service.PresignedUpload, error) {
	s.calls++
	s.lastContentType = req.ContentType
	s.lastSize = req.Size
	if s.err != nil {
		return nil, s.err
	}

	return s.upload, nil
}

func (s *stubNewsVideoService) PresignImageUpload(
	_ context.Context,
	req service.UploadRequest,
) (*service.PresignedUpload, error) {
	s.imageCalls++
	s.imageLastContentType = req.ContentType
	s.imageLastSize = req.Size
	if s.imageErr != nil {
		return nil, s.imageErr
	}

	return s.imageUpload, nil
}

// setupNewsVideoRouter assembles the unified news routes over the stub.
func setupNewsVideoRouter(
	t *testing.T,
	stub *stubNewsVideoService,
	middlewares ...gin.HandlerFunc,
) http.Handler {
	t.Helper()

	httpSrv, err := httptransport.New(httptransport.HTTPConfig{
		AllowedOrigins: []string{allowedOrigin},
	}, nil, handler.NewNewsHandler(stub, middlewares...), handler.NewMediaAdminHandler(stub, middlewares...))
	require.NoError(t, err)

	return httpSrv.Handler()
}

const videoPendingKey = "pending/videos/0123456789abcdef0123456789abcdef.mp4"

// stubNewsImageService is a NewsService double recording the presign inputs.
// It implements the unified handler.NewsService: CRUD methods are inert,
// the two presign methods record the request and return scripted results.
type stubNewsImageService struct {
	calls           int
	lastContentType string
	lastSize        int64
	upload          *service.PresignedUpload
	err             error

	videoCalls           int
	videoLastContentType string
	videoLastSize        int64
	videoUpload          *service.PresignedUpload
	videoErr             error
}

var _ handler.NewsService = (*stubNewsImageService)(nil)

func (s *stubNewsImageService) Create(
	_ context.Context,
	input service.NewsInput,
) (*models.News, error) {
	return r2Article(input), nil
}

func (s *stubNewsImageService) GetBySlug(_ context.Context, slug string) (*models.News, error) {
	news := r2Article(service.NewsInput{})
	news.Slug = slug

	return news, nil
}

func (s *stubNewsImageService) List(
	_ context.Context,
	page int,
	limit int,
	_ string,
	_ string,
) (*service.ListResult, error) {
	return &service.ListResult{Page: page, Limit: limit}, nil
}

func (s *stubNewsImageService) Update(
	_ context.Context,
	slug string,
	input service.NewsInput,
) (*models.News, error) {
	news := r2Article(input)
	news.Slug = slug

	return news, nil
}

// UploadImage is not exercised by these tests.
func (s *stubNewsImageService) UploadImage(_ context.Context, _ service.CoverUpload) (*service.PendingImage, error) {
	return &service.PendingImage{}, nil
}

// ListArchiveImages is not exercised by these tests.
func (s *stubNewsImageService) ListArchiveImages(_ context.Context, _ int, _ int, _ string) (*service.ArchiveImagesResult, error) {
	return &service.ArchiveImagesResult{}, nil
}

// CheckSEO is not exercised by these tests.
func (s *stubNewsImageService) CheckSEO(_ context.Context, _ string, _ string, _ string, _ string) (models.SEODuplicates, error) {
	return models.SEODuplicates{}, nil
}

func (s *stubNewsImageService) Delete(_ context.Context, _ string) error {
	return nil
}

func (s *stubNewsImageService) SaveTranslation(
	_ context.Context,
	_ string,
	_ string,
	_ models.TranslationText,
) (*models.News, error) {
	return r2Article(service.NewsInput{}), nil
}

func (s *stubNewsImageService) Retranslate(_ context.Context, _ string, _ string) (*models.News, error) {
	return r2Article(service.NewsInput{}), nil
}

func (s *stubNewsImageService) PresignImageUpload(
	_ context.Context,
	req service.UploadRequest,
) (*service.PresignedUpload, error) {
	s.calls++
	s.lastContentType = req.ContentType
	s.lastSize = req.Size
	if s.err != nil {
		return nil, s.err
	}

	return s.upload, nil
}

func (s *stubNewsImageService) PresignVideoUpload(
	_ context.Context,
	req service.UploadRequest,
) (*service.PresignedUpload, error) {
	s.videoCalls++
	s.videoLastContentType = req.ContentType
	s.videoLastSize = req.Size
	if s.videoErr != nil {
		return nil, s.videoErr
	}

	return s.videoUpload, nil
}

// setupNewsImageRouter assembles the unified news routes over the stub.
func setupNewsImageRouter(
	t *testing.T,
	stub *stubNewsImageService,
	middlewares ...gin.HandlerFunc,
) http.Handler {
	t.Helper()

	httpSrv, err := httptransport.New(httptransport.HTTPConfig{
		AllowedOrigins: []string{allowedOrigin},
	}, nil, handler.NewNewsHandler(stub, middlewares...), handler.NewMediaAdminHandler(stub, middlewares...))
	require.NoError(t, err)

	return httpSrv.Handler()
}

const imagePendingKey = "pending/images/0123456789abcdef0123456789abcdef.jpg"

const seoCreateBody = `{"category":"Економіка","title":"SEO стаття","text":"Повний текст",` +
	`"meta_description":"Короткий SEO опис",` +
	`"tags":["Технології","Космос"],` +
	`"cover_caption":"Підпис обкладинки","cover_author":"Автор обкладинки",` +
	`"images":[{"url":"https://example.com/first.jpg","caption":"Перше фото","author":"Перший автор"},` +
	`{"url":"https://example.com/second.jpg"}]}`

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

// CheckSEO is not exercised by these tests.
func (s *translationRecordingService) CheckSEO(_ context.Context, _ string, _ string, _ string, _ string) (models.SEODuplicates, error) {
	return models.SEODuplicates{}, nil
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

// newDiscardLogger keeps the real service quiet in the invalid-language test.
func newDiscardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// --- Admin news CRUD: create/list/get/update/delete over JSON ---
func TestCreate_Returns201WithArticle(t *testing.T) {
	router, repo := setupRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news", validBody)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.Len(t, repo.Items, 1)

	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))
	assert.Equal(t, "draft", article["status"])
	assert.Equal(t, "ua", article["language"], "an empty original language defaults to ua")
	assert.NotEmpty(t, article["id"])
	assert.NotEmpty(t, article["created_at"])
}

func TestCreate_MapsMainEventJSON(t *testing.T) {
	router, repo := setupRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news", mainEventBody)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))
	assert.Equal(t, true, article["main_event"])
	require.Len(t, repo.Items, 1)
	for _, item := range repo.Items {
		assert.True(t, item.MainEvent, "the request flag must reach the stored article")
	}
}

func TestCreate_InvalidJSONReturns400(t *testing.T) {
	router, _ := setupRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news", `{"title":`)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "Invalid input", decodeError(t, rec.Body.Bytes()).Error.Message)
}

func TestCreate_MissingTitleReturns400(t *testing.T) {
	router, _ := setupRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news", `{"category":"Економіка"}`)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "Invalid input", decodeError(t, rec.Body.Bytes()).Error.Message)
}

func TestCreate_UnknownCategoryReturns400(t *testing.T) {
	router, _ := setupRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news", `{"category":"Фантастика","title":"Тест","text":"Текст"}`)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, `unknown category "Фантастика"`, decodeError(t, rec.Body.Bytes()).Error.Message)
}

func TestCreate_AcceptsNewCategories(t *testing.T) {
	tests := []struct {
		name     string
		category models.Category
	}{
		{"economics", models.CategoryEconomics},
		{"politics", models.CategoryPolitics},
		{"regional", models.CategoryRegional},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, repo := setupRouter(t)

			body := fmt.Sprintf(`{"category":%q,"title":"Тестова стаття","text":"Повний текст"}`, tt.category)
			rec := doRequest(t, router, http.MethodPost, "/api/admin/news", body)

			require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
			require.Len(t, repo.Items, 1)
			for _, item := range repo.Items {
				assert.Equal(t, tt.category, item.Category,
					"the stored article must keep the requested rubric")
			}
		})
	}
}

func TestCreate_TakenSlugIsAFieldError(t *testing.T) {
	router, repo := setupRouter(t)
	// The slug comes from the title; a taken one is not numbered but reported on the field.
	repo.Conflicts["test"] = true

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news", `{"category":"Економіка","title":"Тест","text":"Текст"}`)

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, decodeError(t, rec.Body.Bytes()).Error.Message, "another article already uses this link")
}

func TestCreate_OversizedBodyReturns413(t *testing.T) {
	router, _ := setupRouter(t)

	huge := strings.Repeat("a", 2<<20)
	body := `{"category":"Економіка","title":"` + huge + `","text":"Текст"}`

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news", body)

	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
	assert.Equal(t, "Request payload too large", decodeError(t, rec.Body.Bytes()).Error.Message)
}

func TestList_ReturnsEnvelope(t *testing.T) {
	router, _ := setupRouter(t)
	require.Equal(t, http.StatusCreated, doRequest(t, router, http.MethodPost, "/api/admin/news", validBody).Code)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news", "")

	require.Equal(t, http.StatusOK, rec.Code)
	var payload struct {
		Items []map[string]any `json:"items"`
		Page  int              `json:"page"`
		Limit int              `json:"limit"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	assert.Len(t, payload.Items, 1)
	assert.Equal(t, 1, payload.Page)
	assert.Equal(t, 20, payload.Limit)
}

func TestList_ReturnsMainEvent(t *testing.T) {
	router, _ := setupRouter(t)
	createArticle(t, router, mainEventBody)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var payload struct {
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	require.Len(t, payload.Items, 1)
	assert.Equal(t, true, payload.Items[0]["main_event"])
}

func TestList_InvalidPaginationReturns400(t *testing.T) {
	router, _ := setupRouter(t)

	for _, query := range []string{"?page=abc", "?page=0", "?limit=0"} {
		rec := doRequest(t, router, http.MethodGet, "/api/admin/news"+query, "")
		require.Equal(t, http.StatusBadRequest, rec.Code, query)
		assert.Equal(t, "Invalid input", decodeError(t, rec.Body.Bytes()).Error.Message, query)
	}
}

func TestList_ClampsLimit(t *testing.T) {
	router, _ := setupRouter(t)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news?limit=1000000", "")

	require.Equal(t, http.StatusOK, rec.Code)
	var payload struct {
		Limit int `json:"limit"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	assert.Equal(t, 100, payload.Limit)
}

func TestGetBySlug_Returns200(t *testing.T) {
	router, _ := setupRouter(t)
	slug := createArticle(t, router, validBody)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Уряд схвалив новий бюджет")
}

func TestGetBySlug_ReturnsMainEvent(t *testing.T) {
	router, _ := setupRouter(t)
	slug := createArticle(t, router, mainEventBody)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))
	assert.Equal(t, true, article["main_event"])
}

func TestGetBySlug_NotFoundReturns404(t *testing.T) {
	router, _ := setupRouter(t)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news/missing-article", "")

	require.Equal(t, http.StatusNotFound, rec.Code)
	body := decodeError(t, rec.Body.Bytes())
	assert.Equal(t, http.StatusNotFound, body.Error.Status)
	assert.Equal(t, "News article not found", body.Error.Message)
}

func TestUpdate_Returns200WithChangedFields(t *testing.T) {
	router, _ := setupRouter(t)
	slug := createArticle(t, router, validBody)

	rec := doRequest(t, router, http.MethodPut, "/api/admin/news/"+slug,
		`{"category":"Міжнародні новини","title":"Оновлений заголовок","text":"Новий текст"}`)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Оновлений заголовок")
	assert.Contains(t, rec.Body.String(), "Міжнародні новини")
}

func TestUpdate_MapsMainEventJSON(t *testing.T) {
	router, repo := setupRouter(t)
	slug := createArticle(t, router, validBody)

	rec := doRequest(t, router, http.MethodPut, "/api/admin/news/"+slug, mainEventBody)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))
	assert.Equal(t, true, article["main_event"])
	require.Len(t, repo.Items, 1)
	for _, item := range repo.Items {
		assert.True(t, item.MainEvent, "the request flag must reach the stored article")
	}
}

func TestUpdate_NotFoundReturns404(t *testing.T) {
	router, _ := setupRouter(t)

	rec := doRequest(t, router, http.MethodPut, "/api/admin/news/missing-article", validBody)

	require.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "News article not found", decodeError(t, rec.Body.Bytes()).Error.Message)
}

func TestDelete_Returns200(t *testing.T) {
	router, repo := setupRouter(t)
	slug := createArticle(t, router, validBody)

	rec := doRequest(t, router, http.MethodDelete, "/api/admin/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Empty(t, repo.Items)
}

func TestDelete_NotFoundReturns404(t *testing.T) {
	router, _ := setupRouter(t)

	rec := doRequest(t, router, http.MethodDelete, "/api/admin/news/missing-article", "")

	require.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "News article not found", decodeError(t, rec.Body.Bytes()).Error.Message)
}

func TestCORS_AllowedOriginIsEchoed(t *testing.T) {
	router, _ := setupRouter(t)

	req := httptest.NewRequest(http.MethodGet, "/api/admin/news", nil)
	req.Header.Set("Origin", allowedOrigin)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	assert.Equal(t, allowedOrigin, rec.Header().Get("Access-Control-Allow-Origin"))
}

func TestCORS_PreflightReturns204(t *testing.T) {
	router, _ := setupRouter(t)

	req := httptest.NewRequest(http.MethodOptions, "/api/admin/news", nil)
	req.Header.Set("Origin", allowedOrigin)
	req.Header.Set("Access-Control-Request-Method", http.MethodPost)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusNoContent, rec.Code)
	assert.Equal(t, allowedOrigin, rec.Header().Get("Access-Control-Allow-Origin"))
}

func TestCORS_DisallowedOriginHasNoHeader(t *testing.T) {
	router, _ := setupRouter(t)

	req := httptest.NewRequest(http.MethodGet, "/api/admin/news", nil)
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	assert.Empty(t, rec.Header().Get("Access-Control-Allow-Origin"))
}

// --- Pagination: has_more on admin lists ---
func TestAdminList_HasMoreReflectsNextPage(t *testing.T) {
	router, _ := setupRouter(t)
	seedAdminArticles(t, router, 3)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news?limit=2", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodeHasMoreList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 2, "the extra probe row must be trimmed from the response")
	assert.True(t, payload.HasMore, "three rows with limit 2 must report a next page")
	assert.Equal(t, 1, payload.Page)
	assert.Equal(t, 2, payload.Limit)
	assert.Contains(t, rec.Body.String(), `"has_more":true`)
}

func TestAdminList_HasMoreFalseOnLastPage(t *testing.T) {
	router, _ := setupRouter(t)
	seedAdminArticles(t, router, 3)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news?limit=10", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodeHasMoreList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 3)
	assert.False(t, payload.HasMore, "a page holding every row must not report a next page")
	assert.Contains(t, rec.Body.String(), `"has_more":false`)
}

func TestPublicList_HasMoreReflectsNextPage(t *testing.T) {
	router, _ := setupPublicRouter(t)
	createAdminArticle(t, router, "Спорт", "Перша опублікована", "published")
	createAdminArticle(t, router, "Спорт", "Друга опублікована", "published")
	createAdminArticle(t, router, "Спорт", "Третя опублікована", "published")

	rec := doRequest(t, router, http.MethodGet, "/api/news?limit=2", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodeHasMoreList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 2, "the extra probe row must be trimmed from the response")
	assert.True(t, payload.HasMore, "three rows with limit 2 must report a next page")
	assert.Equal(t, 1, payload.Page)
	assert.Equal(t, 2, payload.Limit)
	assert.Contains(t, rec.Body.String(), `"has_more":true`)
}

func TestPublicList_HasMoreFalseOnLastPage(t *testing.T) {
	router, _ := setupPublicRouter(t)
	createAdminArticle(t, router, "Спорт", "Єдина опублікована", "published")

	rec := doRequest(t, router, http.MethodGet, "/api/news?limit=10", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodeHasMoreList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1)
	assert.False(t, payload.HasMore, "a page holding every row must not report a next page")
	assert.Contains(t, rec.Body.String(), `"has_more":false`)
}

func TestPublicSearch_HasMoreAlwaysFalse(t *testing.T) {
	router, repo := setupPublicRouter(t)
	seedSearchNews(t, repo, "search-first", "Пошукова стаття перша",
		models.CategoryEconomics, models.StatusPublished, time.Now())
	seedSearchNews(t, repo, "search-second", "Пошукова стаття друга",
		models.CategoryEconomics, models.StatusPublished, time.Now())

	rec := doRequest(t, router, http.MethodGet, "/api/news/search?q="+url.QueryEscape("пошукова"), "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodeHasMoreList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 2)
	assert.False(t, payload.HasMore, "search is a single suggestion page and never reports a next page")
	assert.Contains(t, rec.Body.String(), `"has_more":false`)
}

// --- Slug: the editor sets the article link ---

func TestAdminCreate_JSONSlugReachesService(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news",
		`{"category":"Економіка","title":"JSON стаття","text":"Текст","slug":"json-stattia"}`)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)
	assert.Equal(t, "json-stattia", stub.creates[0].Slug)
}

func TestAdminUpdate_JSONSlugReachesService(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	rec := doRequest(t, router, http.MethodPut, "/api/admin/news/"+r2ArticleSlug,
		`{"category":"Економіка","title":"JSON стаття","text":"Текст","slug":"novyi-slug"}`)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, stub.updates, 1)
	assert.Equal(t, "novyi-slug", stub.updates[0].Slug)
}

func TestAdminCreate_MultipartSlugReachesService(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Мультипарт стаття"},
			{name: "text", value: "Повний текст"},
			{name: "slug", value: "multypart-stattia"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)
	assert.Equal(t, "multypart-stattia", stub.creates[0].Slug)
}

func TestAdminCreate_JSONFileNamesReachService(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news",
		`{"category":"Економіка","title":"JSON стаття","text":"Текст","cover_url":"https://example.com/c.jpg",`+
			`"cover_file_name":"Кіт на даху","images":[{"url":"https://example.com/a.jpg","file_name":"Перше фото"},`+
			`{"url":"https://example.com/b.jpg"}]}`)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)
	assert.Equal(t, "Кіт на даху", stub.creates[0].CoverFileName)
	require.Len(t, stub.creates[0].Images, 2)
	assert.Equal(t, "Перше фото", stub.creates[0].Images[0].FileName)
	assert.Empty(t, stub.creates[0].Images[1].FileName)
}

func TestAdminCreate_MultipartCoverFileNameReachesService(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Мультипарт стаття"},
			{name: "text", value: "Повний текст"},
			{name: "cover_file_name", value: "Обкладинка"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)
	assert.Equal(t, "Обкладинка", stub.creates[0].CoverFileName)
}

func TestAdminSEOCheck_ReportsTakenSlug(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	stub.seoResult = models.SEODuplicates{Slug: true}

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news/seo-check",
		`{"title":"Заголовок","slug":"potochnyi","new_slug":"zainiatyi"}`)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, stub.seoChecks, 1)
	assert.Equal(t, [4]string{"Заголовок", "", "potochnyi", "zainiatyi"}, stub.seoChecks[0])

	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, true, body["slug_taken"])
	assert.Equal(t, false, body["title_taken"])
	assert.Equal(t, false, body["meta_description_taken"])
}

// --- Cover uploads: multipart cover file handling and size limits ---
// TestAdminCreate_MultipartCover_PassesBytesToService verifies that a
// multipart create maps every text field and forwards the cover file.
func TestAdminCreate_MultipartCover_PassesBytesToService(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	coverBytes := []byte("fake-jpeg-bytes")
	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Мультипарт стаття"},
			{name: "text", value: "Повний текст"},
			{name: "language", value: "ua"},
			{name: "main_event", value: "true"},
		},
		&multipartFile{
			field:       "cover",
			filename:    "cover.jpg",
			contentType: "image/jpeg",
			body:        coverBytes,
		},
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)

	input := stub.creates[0]
	require.NotNil(t, input.Cover, "the cover file must reach the service")
	assert.Equal(t, "cover.jpg", input.Cover.Filename)
	assert.Equal(t, "image/jpeg", input.Cover.ContentType)
	assert.Equal(t, int64(len(coverBytes)), input.Cover.Size)
	require.Len(t, stub.coverBodies, 1)
	assert.Equal(t, coverBytes, stub.coverBodies[0],
		"the opened cover body must be forwarded unchanged")

	assert.Equal(t, models.Category("Економіка"), input.Category)
	assert.Equal(t, "Мультипарт стаття", input.Title)
	assert.Equal(t, "Повний текст", input.Text)
	assert.Equal(t, "ua", input.Language)
	assert.True(t, input.MainEvent, "the main_event form field must map onto the input")
}

// TestAdminCreate_JSONWithoutCover_StillWorks verifies the existing JSON path
// is untouched and does not invent a cover.
func TestAdminCreate_JSONWithoutCover_StillWorks(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news",
		`{"category":"Економіка","title":"JSON стаття","text":"Текст"}`)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)

	input := stub.creates[0]
	assert.Nil(t, input.Cover, "a JSON request must not produce a cover upload")
	assert.Equal(t, models.Category("Економіка"), input.Category)
	assert.Equal(t, "JSON стаття", input.Title)
	assert.Equal(t, "Текст", input.Text)

	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))
	assert.Equal(t, "JSON стаття", article["title"])
}

// TestAdminUpdate_MultipartCover_PassesBytesToService verifies that a
// multipart update forwards the cover file to the service.
func TestAdminUpdate_MultipartCover_PassesBytesToService(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	coverBytes := []byte("fake-png-bytes")
	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Міжнародні новини"},
			{name: "title", value: "Оновлений заголовок"},
			{name: "text", value: "Новий текст"},
		},
		&multipartFile{
			field:       "cover",
			filename:    "new-cover.png",
			contentType: "image/png",
			body:        coverBytes,
		},
	)

	rec := doMultipartRequest(t, router, http.MethodPut,
		"/api/admin/news/"+r2ArticleSlug, body, contentType)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, stub.updates, 1)

	input := stub.updates[0]
	require.NotNil(t, input.Cover, "the cover file must reach the service")
	assert.Equal(t, "new-cover.png", input.Cover.Filename)
	assert.Equal(t, "image/png", input.Cover.ContentType)
	assert.Equal(t, int64(len(coverBytes)), input.Cover.Size)
	require.Len(t, stub.coverBodies, 1)
	assert.Equal(t, coverBytes, stub.coverBodies[0],
		"the opened cover body must be forwarded unchanged")

	assert.Equal(t, models.Category("Міжнародні новини"), input.Category)
	assert.Equal(t, "Оновлений заголовок", input.Title)
	assert.Equal(t, "Новий текст", input.Text)
}

// TestAdminCreate_InvalidBoolField_Rejected verifies a non-boolean form flag
// is a client error rather than being silently treated as false.
func TestAdminCreate_InvalidBoolField_Rejected(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Некоректний прапорець"},
			{name: "main_event", value: "yes"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Equal(t, "Invalid input", decodeError(t, rec.Body.Bytes()).Error.Message)
	assert.Zero(t, stub.createCalls, "an invalid boolean must not reach the service")
}

// TestAdminCreate_MultipartWithoutCover_Works verifies a multipart create
// without a file part is still valid and does not invent a cover.
func TestAdminCreate_MultipartWithoutCover_Works(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Без обкладинки"},
			{name: "text", value: "Повний текст"},
			{name: "language", value: "ua"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)

	input := stub.creates[0]
	assert.Nil(t, input.Cover, "a multipart form without a file part must not have a cover")
	assert.Equal(t, "Економіка", string(input.Category))
	assert.Equal(t, "Без обкладинки", input.Title)
	assert.Equal(t, "Повний текст", input.Text)
	assert.Equal(t, "ua", input.Language)
}

// TestAdminCreate_MultipartMissingTitle_Rejected verifies the required fields
// are enforced for multipart requests too. Validation lives in the service, so
// the request reaches it and its error is mapped centrally onto the envelope.
func TestAdminCreate_MultipartMissingTitle_Rejected(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	// The real service rejects an empty title with this field-scoped error.
	stub.createErr = errs.NewValidationError("title", "title is required")

	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "text", value: "Повний текст"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Equal(t, 1, stub.createCalls,
		"validation happens in the service, so the request must reach it")
	require.Len(t, stub.creates, 1)
	assert.Empty(t, stub.creates[0].Title, "the transport must forward the missing title unchanged")

	errBody := decodeError(t, rec.Body.Bytes())
	assert.Equal(t, http.StatusBadRequest, errBody.Error.Status)
	assert.Equal(t, "title is required", errBody.Error.Message)
}

// TestAdminCreate_MultipartTooLarge_Rejected verifies an oversized multipart
// body is rejected as a payload error before reaching the service.
func TestAdminCreate_MultipartTooLarge_Rejected(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Завелика стаття"},
			{name: "text", value: "Повний текст"},
		},
		&multipartFile{
			field:       "cover",
			filename:    "huge.jpg",
			contentType: "image/jpeg",
			size:        12 << 20,
		},
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, rec.Body.String())
	assert.Equal(t, "Request payload too large", decodeError(t, rec.Body.Bytes()).Error.Message)
	assert.Zero(t, stub.createCalls, "an oversized body must not reach the service")
	assert.Empty(t, stub.creates)
}

// --- Video: presign endpoint /video-uploads and video fields in requests/responses ---
func TestNewsVideoUpload_PresignSuccess_ReturnsShapeAndForwardsInput(t *testing.T) {
	expiresAt := time.Now().UTC().Truncate(time.Second).Add(15 * time.Minute)
	stub := &stubNewsVideoService{upload: &service.PresignedUpload{
		Key:       videoPendingKey,
		UploadURL: "https://r2.example.com/put",
		ExpiresAt: expiresAt,
	}}
	router := setupNewsVideoRouter(t, stub)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news/video-uploads",
		`{"content_type":"video/mp4","size":1048576}`)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, 1, stub.calls)
	assert.Equal(t, "video/mp4", stub.lastContentType, "the service must receive the exact content type")
	assert.Equal(t, int64(1048576), stub.lastSize, "the service must receive the exact size")

	var payload map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	assert.Equal(t, videoPendingKey, payload["key"])
	assert.Equal(t, "https://r2.example.com/put", payload["upload_url"])
	rawExpires, ok := payload["expires_at"].(string)
	require.True(t, ok, "expires_at must be a string, got %v", payload["expires_at"])
	parsed, err := time.Parse(time.RFC3339Nano, rawExpires)
	require.NoError(t, err, "expires_at must be RFC3339")
	assert.WithinDuration(t, expiresAt, parsed, time.Second)
}

func TestNewsVideoUpload_PresignMalformedJSON_Returns400(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"truncated", `{"content_type":`},
		{"wrong type", `{"content_type":42,"size":"huge"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := &stubNewsVideoService{upload: &service.PresignedUpload{}}
			router := setupNewsVideoRouter(t, stub)

			rec := doRequest(t, router, http.MethodPost, "/api/admin/news/video-uploads", tt.body)

			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Equal(t, "Invalid input", decodeError(t, rec.Body.Bytes()).Error.Message)
			assert.Zero(t, stub.calls, "malformed input must not reach the service")
		})
	}
}

func TestNewsVideoUpload_PresignValidationError_Returns400(t *testing.T) {
	stub := &stubNewsVideoService{err: errs.NewValidationError("content_type", "video must be mp4 or webm")}
	router := setupNewsVideoRouter(t, stub)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news/video-uploads",
		`{"content_type":"video/avi","size":10}`)

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Equal(t, "video must be mp4 or webm", decodeError(t, rec.Body.Bytes()).Error.Message)
	assert.Equal(t, 1, stub.calls)
}

func TestNewsVideoUpload_PresignServiceUnavailable_Returns503(t *testing.T) {
	stub := &stubNewsVideoService{err: errs.ErrServiceUnavailable}
	router := setupNewsVideoRouter(t, stub)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news/video-uploads",
		`{"content_type":"video/mp4","size":10}`)

	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	assert.Equal(t, "Service unavailable", decodeError(t, rec.Body.Bytes()).Error.Message)
}

func TestNewsVideoUpload_MiddlewareBlocks_Returns401(t *testing.T) {
	block := func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) }
	stub := &stubNewsVideoService{upload: &service.PresignedUpload{}}
	router := setupNewsVideoRouter(t, stub, block)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news/video-uploads",
		`{"content_type":"video/mp4","size":10}`)

	require.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
	assert.Zero(t, stub.calls, "an aborted request must not reach the service")
}

func TestNewsCreate_JSONForwardsVideoFields(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news",
		`{"category":"Економіка","title":"Відео стаття","text":"Текст",`+
			`"video_key":"`+videoPendingKey+`","video_url":"https://youtu.be/dQw4w9WgXcQ"}`)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)
	assert.Equal(t, videoPendingKey, stub.creates[0].VideoKey)
	assert.Equal(t, "https://youtu.be/dQw4w9WgXcQ", stub.creates[0].VideoURL)
}

func TestNewsUpdate_JSONForwardsVideoFields(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	rec := doRequest(t, router, http.MethodPut, "/api/admin/news/"+r2ArticleSlug,
		`{"category":"Економіка","title":"Оновлена","text":"Текст",`+
			`"video_key":"`+videoPendingKey+`","video_url":"https://vimeo.com/123456789"}`)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, stub.updates, 1)
	assert.Equal(t, videoPendingKey, stub.updates[0].VideoKey)
	assert.Equal(t, "https://vimeo.com/123456789", stub.updates[0].VideoURL)
}

func TestNewsCreate_MultipartForwardsVideoFields(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Мультипарт відео"},
			{name: "text", value: "Повний текст"},
			{name: "video_key", value: videoPendingKey},
			{name: "video_url", value: "https://youtu.be/dQw4w9WgXcQ"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)
	assert.Equal(t, videoPendingKey, stub.creates[0].VideoKey)
	assert.Equal(t, "https://youtu.be/dQw4w9WgXcQ", stub.creates[0].VideoURL)
}

func TestNewsUpdate_MultipartForwardsVideoFields(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Оновлена"},
			{name: "text", value: "Новий текст"},
			{name: "video_key", value: videoPendingKey},
			{name: "video_url", value: "https://vimeo.com/123456789"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPut,
		"/api/admin/news/"+r2ArticleSlug, body, contentType)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, stub.updates, 1)
	assert.Equal(t, videoPendingKey, stub.updates[0].VideoKey)
	assert.Equal(t, "https://vimeo.com/123456789", stub.updates[0].VideoURL)
}

func TestNewsRequest_ToInput_MapsVideoFields(t *testing.T) {
	req := dto.NewsRequest{
		Category: "Економіка",
		Title:    "Відео",
		VideoKey: videoPendingKey,
		VideoURL: "https://youtu.be/dQw4w9WgXcQ",
	}

	input := req.ToInput()

	assert.Equal(t, videoPendingKey, input.VideoKey)
	assert.Equal(t, "https://youtu.be/dQw4w9WgXcQ", input.VideoURL)
}

func TestNewsToResponse_VideoShapes(t *testing.T) {
	tests := []struct {
		name string
		kind models.VideoKind
		url  string
	}{
		{"file", models.VideoKindFile, "https://cdn.example.com/videos/a.mp4"},
		{"embed", models.VideoKindEmbed, "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			news := &models.News{
				Category: models.CategoryEconomics,
				Title:    "Відео",
				Media:    models.Media{Video: &models.Video{Kind: tt.kind, URL: tt.url}},
			}

			resp := dto.NewsToResponse(news)

			require.NotNil(t, resp.Video)
			assert.Equal(t, string(tt.kind), resp.Video.Kind)
			assert.Equal(t, tt.url, resp.Video.URL)
		})
	}
}

func TestNewsToResponse_NilVideoIsNull(t *testing.T) {
	resp := dto.NewsToResponse(&models.News{Category: models.CategoryEconomics, Title: "Без відео"})

	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Contains(t, decoded, "video", "a missing video must serialize as null, not be omitted")
	assert.Nil(t, decoded["video"])
}

func TestNewsToPublicDetailResponse_VideoShapes(t *testing.T) {
	tests := []struct {
		name string
		kind models.VideoKind
		url  string
	}{
		{"file", models.VideoKindFile, "https://cdn.example.com/videos/a.mp4"},
		{"embed", models.VideoKindEmbed, "https://player.vimeo.com/video/123456789"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			news := &models.News{
				Slug:     "video-article",
				Category: models.CategoryEconomics,
				Title:    "Відео",
				Media:    models.Media{Video: &models.Video{Kind: tt.kind, URL: tt.url}},
			}

			resp := dto.NewsToPublicDetailResponse(news)

			require.NotNil(t, resp.Video)
			assert.Equal(t, string(tt.kind), resp.Video.Kind)
			assert.Equal(t, tt.url, resp.Video.URL)
		})
	}
}

func TestNewsToPublicDetailResponse_NilVideoIsNull(t *testing.T) {
	resp := dto.NewsToPublicDetailResponse(&models.News{Slug: "plain", Title: "Без відео"})

	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Contains(t, decoded, "video", "a missing video must serialize as null, not be omitted")
	assert.Nil(t, decoded["video"])
}

func TestNewsToPublicResponse_OmitsVideoKey(t *testing.T) {
	resp := dto.NewsToPublicResponse(&models.News{
		Slug:     "video-article",
		Category: models.CategoryEconomics,
		Title:    "Відео",
		Media:    models.Media{Video: &models.Video{Kind: models.VideoKindFile, URL: "https://cdn.example.com/videos/a.mp4"}},
	})

	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"video"`, "public list items must not expose a video key")
}

func TestAdminGet_VideoIsExposed(t *testing.T) {
	router, repo := setupRouter(t)
	slug := createArticle(t, router, validBody)
	for _, item := range repo.Items {
		item.Media.Video = &models.Video{Kind: models.VideoKindFile, URL: "https://cdn.example.com/videos/a.mp4"}
	}

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))
	video, ok := article["video"].(map[string]any)
	require.True(t, ok, "admin detail must contain a video object, got %v", article["video"])
	assert.Equal(t, "file", video["kind"])
	assert.Equal(t, "https://cdn.example.com/videos/a.mp4", video["url"])
}

func TestAdminCreate_VideoEmbedIsExposed(t *testing.T) {
	router, _ := setupRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news",
		`{"category":"Економіка","title":"Вбудоване відео","text":"Текст",`+
			`"video_url":"https://youtu.be/dQw4w9WgXcQ"}`)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))
	video, ok := article["video"].(map[string]any)
	require.True(t, ok, "admin create must echo the embed video, got %v", article["video"])
	assert.Equal(t, "embed", video["kind"])
	assert.Equal(t, "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ", video["url"])
}

func TestPublicDetail_VideoIsExposed(t *testing.T) {
	router, repo := setupPublicRouter(t)
	slug := createArticle(t, router, publishedBody)
	for _, item := range repo.Items {
		if item.Slug == slug {
			item.Media.Video = &models.Video{
				Kind: models.VideoKindEmbed,
				URL:  "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ",
			}
		}
	}

	rec := doRequest(t, router, http.MethodGet, "/api/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	detail := decodePublicDetail(t, rec.Body.Bytes())
	video, ok := detail["video"].(map[string]any)
	require.True(t, ok, "public detail must contain a video object, got %v", detail["video"])
	assert.Equal(t, "embed", video["kind"])
	assert.Equal(t, "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ", video["url"])
}

func TestPublicList_VideoIsAbsent(t *testing.T) {
	router, repo := setupPublicRouter(t)
	slug := createArticle(t, router, publishedBody)
	for _, item := range repo.Items {
		if item.Slug == slug {
			item.Media.Video = &models.Video{Kind: models.VideoKindFile, URL: "https://cdn.example.com/videos/a.mp4"}
		}
	}

	rec := doRequest(t, router, http.MethodGet, "/api/news", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1)
	assert.NotContains(t, payload.Items[0], "video", "public list items must not expose a video key")
}

// --- Images: presign endpoint /image-uploads and images in requests/responses ---
func TestNewsImageUpload_PresignSuccess_ReturnsShapeAndForwardsInput(t *testing.T) {
	expiresAt := time.Now().UTC().Truncate(time.Second).Add(15 * time.Minute)
	stub := &stubNewsImageService{upload: &service.PresignedUpload{
		Key:       imagePendingKey,
		UploadURL: "https://r2.example.com/put",
		ExpiresAt: expiresAt,
	}}
	router := setupNewsImageRouter(t, stub)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news/image-uploads",
		`{"content_type":"image/jpeg","size":1048576}`)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, 1, stub.calls)
	assert.Equal(t, "image/jpeg", stub.lastContentType, "the service must receive the exact content type")
	assert.Equal(t, int64(1048576), stub.lastSize, "the service must receive the exact size")

	var payload map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	assert.Equal(t, imagePendingKey, payload["key"])
	assert.Equal(t, "https://r2.example.com/put", payload["upload_url"])
	rawExpires, ok := payload["expires_at"].(string)
	require.True(t, ok, "expires_at must be a string, got %v", payload["expires_at"])
	parsed, err := time.Parse(time.RFC3339Nano, rawExpires)
	require.NoError(t, err, "expires_at must be RFC3339")
	assert.WithinDuration(t, expiresAt, parsed, time.Second)
}

func TestNewsImageUpload_PresignMalformedJSON_Returns400(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"truncated", `{"content_type":`},
		{"wrong type", `{"content_type":42,"size":"huge"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := &stubNewsImageService{upload: &service.PresignedUpload{}}
			router := setupNewsImageRouter(t, stub)

			rec := doRequest(t, router, http.MethodPost, "/api/admin/news/image-uploads", tt.body)

			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Equal(t, "Invalid input", decodeError(t, rec.Body.Bytes()).Error.Message)
			assert.Zero(t, stub.calls, "malformed input must not reach the service")
		})
	}
}

func TestNewsImageUpload_PresignValidationError_Returns400(t *testing.T) {
	stub := &stubNewsImageService{err: errs.NewValidationError("content_type", "image must be jpg, png, webp or gif")}
	router := setupNewsImageRouter(t, stub)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news/image-uploads",
		`{"content_type":"image/tiff","size":10}`)

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Equal(t, "image must be jpg, png, webp or gif", decodeError(t, rec.Body.Bytes()).Error.Message)
	assert.Equal(t, 1, stub.calls)
}

func TestNewsImageUpload_PresignServiceUnavailable_Returns503(t *testing.T) {
	stub := &stubNewsImageService{err: errs.ErrServiceUnavailable}
	router := setupNewsImageRouter(t, stub)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news/image-uploads",
		`{"content_type":"image/jpeg","size":10}`)

	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	assert.Equal(t, "Service unavailable", decodeError(t, rec.Body.Bytes()).Error.Message)
}

func TestNewsImageUpload_MiddlewareBlocks_Returns401(t *testing.T) {
	block := func(c *gin.Context) { c.AbortWithStatus(http.StatusUnauthorized) }
	stub := &stubNewsImageService{upload: &service.PresignedUpload{}}
	router := setupNewsImageRouter(t, stub, block)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news/image-uploads",
		`{"content_type":"image/jpeg","size":10}`)

	require.Equal(t, http.StatusUnauthorized, rec.Code, rec.Body.String())
	assert.Zero(t, stub.calls, "an aborted request must not reach the service")
}

func TestNewsCreate_JSONForwardsImages(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news",
		`{"category":"Економіка","title":"Стаття з фото","text":"Текст",`+
			`"images":[{"url":"`+imagePendingKey+`","caption":"Перше фото","author":"Автор"},`+
			`{"url":"https://example.com/extra.jpg"}]}`)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)
	assert.Equal(t, []service.ImageInput{
		{URL: imagePendingKey, Caption: "Перше фото", Author: "Автор"},
		{URL: "https://example.com/extra.jpg"},
	}, stub.creates[0].Images)
}

func TestNewsUpdate_JSONForwardsImages(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	rec := doRequest(t, router, http.MethodPut, "/api/admin/news/"+r2ArticleSlug,
		`{"category":"Економіка","title":"Оновлена","text":"Текст",`+
			`"images":[{"url":"https://example.com/kept.jpg"},`+
			`{"url":"`+imagePendingKey+`","caption":"Друге фото","author":"Фотохудожник"}]}`)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, stub.updates, 1)
	assert.Equal(t, []service.ImageInput{
		{URL: "https://example.com/kept.jpg"},
		{URL: imagePendingKey, Caption: "Друге фото", Author: "Фотохудожник"},
	}, stub.updates[0].Images)
}

func TestNewsCreate_MultipartForwardsImagesInOrder(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Мультипарт фото"},
			{name: "text", value: "Повний текст"},
			{name: "images", value: "https://example.com/first.jpg"},
			{name: "images", value: imagePendingKey},
			{name: "images", value: "https://example.com/third.jpg"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)
	assert.Equal(t,
		[]service.ImageInput{
			{URL: "https://example.com/first.jpg"},
			{URL: imagePendingKey},
			{URL: "https://example.com/third.jpg"},
		},
		stub.creates[0].Images,
		"repeated images fields must reach the service in order")
}

func TestNewsUpdate_MultipartForwardsImagesInOrder(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Оновлена"},
			{name: "text", value: "Новий текст"},
			{name: "images", value: imagePendingKey},
			{name: "images", value: "https://example.com/second.jpg"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPut,
		"/api/admin/news/"+r2ArticleSlug, body, contentType)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, stub.updates, 1)
	assert.Equal(t,
		[]service.ImageInput{
			{URL: imagePendingKey},
			{URL: "https://example.com/second.jpg"},
		},
		stub.updates[0].Images,
		"repeated images fields must reach the service in order")
}

func TestNewsCreate_MultipartWithoutImages_KeepsNil(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Без фото"},
			{name: "text", value: "Повний текст"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)
	assert.Nil(t, stub.creates[0].Images, "a form without images fields must leave images untouched")
}

func TestNewsRequest_ToInput_MapsImagesInOrder(t *testing.T) {
	body := `{"category":"Економіка","title":"Фото","images":[` +
		`{"url":"` + imagePendingKey + `"},` +
		`{"url":"https://example.com/kept.jpg","caption":"Збережене","author":"Автор"},` +
		`{"url":"https://example.com/new.jpg"}]}`
	var req dto.NewsRequest
	require.NoError(t, json.Unmarshal([]byte(body), &req))

	input := req.ToInput()

	assert.Equal(t, []service.ImageInput{
		{URL: imagePendingKey},
		{URL: "https://example.com/kept.jpg", Caption: "Збережене", Author: "Автор"},
		{URL: "https://example.com/new.jpg"},
	}, input.Images, "image order is the display order and must survive")
}

func TestNewsRequest_ToInput_PreservesImagesNilVersusEmpty(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantNil bool
	}{
		{"missing key", `{"category":"Економіка","title":"Без фото"}`, true},
		{"empty array", `{"category":"Економіка","title":"Без фото","images":[]}`, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req dto.NewsRequest
			require.NoError(t, json.Unmarshal([]byte(tt.body), &req))

			input := req.ToInput()

			if tt.wantNil {
				assert.Nil(t, input.Images, "a missing images key must keep the current images")
			} else {
				require.NotNil(t, input.Images, "an explicit empty list must replace the images")
				assert.Empty(t, input.Images)
			}
		})
	}
}

func TestNewsToResponse_ImagesDefaultToEmptyArray(t *testing.T) {
	tests := []struct {
		name   string
		images []string
	}{
		{"nil", nil},
		{"empty", []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := dto.NewsToResponse(&models.News{
				Category: models.CategoryEconomics,
				Title:    "Без фото",
				Media:    models.Media{Images: testsupport.Photos(tt.images, nil, nil)},
			})

			require.NotNil(t, resp.Images, "admin images must never be null")
			assert.Empty(t, resp.Images)

			raw, err := json.Marshal(resp)
			require.NoError(t, err)
			assert.Contains(t, string(raw), `"images":[]`, "admin images must serialize as an empty array")
		})
	}
}

func TestNewsToResponse_ImagesPreserveOrder(t *testing.T) {
	resp := dto.NewsToResponse(&models.News{
		Category: models.CategoryEconomics,
		Title:    "З фото",
		Media:    models.Media{Images: testsupport.Photos([]string{"https://cdn.example.com/images/b-first.jpg", "https://cdn.example.com/images/a-second.jpg"}, []string{"Перше фото", ""}, []string{"Анна", ""})},
	})

	var decoded struct {
		Images []map[string]any `json:"images"`
	}
	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &decoded))

	assert.Equal(t, []map[string]any{
		{"url": "https://cdn.example.com/images/b-first.jpg", "caption": "Перше фото", "author": "Анна"},
		{"url": "https://cdn.example.com/images/a-second.jpg", "caption": "", "author": ""},
	}, decoded.Images, "image order, captions and authors must survive")
}

func TestNewsToPublicDetailResponse_ImagesDefaultToEmptyArray(t *testing.T) {
	tests := []struct {
		name   string
		images []string
	}{
		{"nil", nil},
		{"empty", []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := dto.NewsToPublicDetailResponse(&models.News{
				Slug:  "plain",
				Title: "Без фото",
				Media: models.Media{Images: testsupport.Photos(tt.images, nil, nil)},
			})

			require.NotNil(t, resp.Images, "public detail images must never be null")
			assert.Empty(t, resp.Images)

			raw, err := json.Marshal(resp)
			require.NoError(t, err)
			assert.Contains(t, string(raw), `"images":[]`, "public detail images must serialize as an empty array")
		})
	}
}

func TestNewsToPublicDetailResponse_ImagesPreserveOrder(t *testing.T) {
	resp := dto.NewsToPublicDetailResponse(&models.News{
		Slug:     "image-article",
		Category: models.CategoryEconomics,
		Title:    "З фото",
		Media:    models.Media{Images: testsupport.Photos([]string{"https://cdn.example.com/images/b-first.jpg", "https://cdn.example.com/images/a-second.jpg"}, []string{"Перше фото", ""}, []string{"Анна", ""})},
	})

	var decoded struct {
		Images []map[string]any `json:"images"`
	}
	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &decoded))

	assert.Equal(t, []map[string]any{
		{"url": "https://cdn.example.com/images/b-first.jpg", "caption": "Перше фото", "author": "Анна"},
		{"url": "https://cdn.example.com/images/a-second.jpg", "caption": "", "author": ""},
	}, decoded.Images, "image order, captions and authors must survive")
}

func TestNewsToPublicResponse_OmitsImages(t *testing.T) {
	resp := dto.NewsToPublicResponse(&models.News{
		Slug:     "image-article",
		Category: models.CategoryEconomics,
		Title:    "З фото",
		Media:    models.Media{Images: testsupport.Photos([]string{"https://cdn.example.com/images/a.jpg"}, nil, nil)},
	})

	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"images"`, "public list items must not expose a images key")
}

func TestAdminGet_ImagesAreExposed(t *testing.T) {
	router, repo := setupRouter(t)
	slug := createArticle(t, router, validBody)
	for _, item := range repo.Items {
		item.Media.Images = testsupport.Photos([]string{"https://cdn.example.com/images/a.jpg", "https://cdn.example.com/images/b.jpg"}, []string{"Фото A", ""}, []string{"Автор A", ""})
	}

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))
	got, ok := article["images"].([]any)
	require.True(t, ok, "admin detail must contain a images array, got %v", article["images"])
	assert.Equal(t, []any{
		map[string]any{"url": "https://cdn.example.com/images/a.jpg", "caption": "Фото A", "author": "Автор A"},
		map[string]any{"url": "https://cdn.example.com/images/b.jpg", "caption": "", "author": ""},
	}, got)
}

func TestAdminGet_ImagesDefaultToEmptyArray(t *testing.T) {
	router, _ := setupRouter(t)
	slug := createArticle(t, router, validBody)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))
	images, ok := article["images"].([]any)
	require.True(t, ok, "admin detail without images must expose an array, got %v", article["images"])
	assert.Empty(t, images)
	assert.Contains(t, rec.Body.String(), `"images":[]`)
}

func TestPublicDetail_ImagesAreExposed(t *testing.T) {
	router, repo := setupPublicRouter(t)
	slug := createArticle(t, router, publishedBody)
	for _, item := range repo.Items {
		if item.Slug == slug {
			item.Media.Images = testsupport.Photos([]string{"https://cdn.example.com/images/a.jpg", "https://cdn.example.com/images/b.jpg"}, []string{"Фото A", ""}, []string{"Автор A", ""})
		}
	}

	rec := doRequest(t, router, http.MethodGet, "/api/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	detail := decodePublicDetail(t, rec.Body.Bytes())
	got, ok := detail["images"].([]any)
	require.True(t, ok, "public detail must contain a images array, got %v", detail["images"])
	assert.Equal(t, []any{
		map[string]any{"url": "https://cdn.example.com/images/a.jpg", "caption": "Фото A", "author": "Автор A"},
		map[string]any{"url": "https://cdn.example.com/images/b.jpg", "caption": "", "author": ""},
	}, got)
}

func TestPublicDetail_ImagesDefaultToEmptyArray(t *testing.T) {
	router, _ := setupPublicRouter(t)
	slug := createArticle(t, router, publishedBody)

	rec := doRequest(t, router, http.MethodGet, "/api/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	detail := decodePublicDetail(t, rec.Body.Bytes())
	images, ok := detail["images"].([]any)
	require.True(t, ok, "public detail without images must expose an array, got %v", detail["images"])
	assert.Empty(t, images)
	assert.Contains(t, rec.Body.String(), `"images":[]`)
}

func TestPublicList_ImagesAreAbsent(t *testing.T) {
	router, repo := setupPublicRouter(t)
	slug := createArticle(t, router, publishedBody)
	for _, item := range repo.Items {
		if item.Slug == slug {
			item.Media.Images = testsupport.Photos([]string{"https://cdn.example.com/images/a.jpg"}, nil, nil)
		}
	}

	rec := doRequest(t, router, http.MethodGet, "/api/news", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	payload := decodePublicList(t, rec.Body.Bytes())
	require.Len(t, payload.Items, 1)
	assert.NotContains(t, payload.Items[0], "images", "public list items must not expose a images key")
}

// --- Hero: the site-wide «Головна подія» flag in JSON, multipart and responses ---
// JSON and multipart create/update forward "hero"; admin and public payloads
// expose it back. The removed "featured" flag must stay absent everywhere.

const heroBody = `{"category":"Економіка","title":"Головна подія дня","text":"Повний текст","hero":true}`

func TestCreate_MapsHeroJSON(t *testing.T) {
	router, repo := setupRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news", heroBody)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))
	assert.Equal(t, true, article["hero"])
	require.Len(t, repo.Items, 1)
	for _, item := range repo.Items {
		assert.True(t, item.Hero, "the request flag must reach the stored article")
	}
}

func TestUpdate_MapsHeroJSON(t *testing.T) {
	router, repo := setupRouter(t)
	slug := createArticle(t, router, validBody)

	rec := doRequest(t, router, http.MethodPut, "/api/admin/news/"+slug, heroBody)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))
	assert.Equal(t, true, article["hero"])
	require.Len(t, repo.Items, 1)
	for _, item := range repo.Items {
		assert.True(t, item.Hero, "the request flag must reach the stored article")
	}
}

func TestList_ReturnsHero(t *testing.T) {
	router, _ := setupRouter(t)
	createArticle(t, router, heroBody)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var payload struct {
		Items []map[string]any `json:"items"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	require.Len(t, payload.Items, 1)
	assert.Equal(t, true, payload.Items[0]["hero"])
}

func TestGetBySlug_ReturnsHero(t *testing.T) {
	router, _ := setupRouter(t)
	slug := createArticle(t, router, heroBody)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))
	assert.Equal(t, true, article["hero"])
}

func TestNewsCreate_MultipartForwardsHero(t *testing.T) {
	router, repo := setupRouter(t)

	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Мультипарт герой"},
			{name: "text", value: "Повний текст"},
			{name: "hero", value: "true"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))
	assert.Equal(t, true, article["hero"])
	require.Len(t, repo.Items, 1)
	for _, item := range repo.Items {
		assert.True(t, item.Hero, "the hero form field must reach the stored article")
	}
}

func TestNewsUpdate_MultipartForwardsHero(t *testing.T) {
	router, repo := setupRouter(t)
	slug := createArticle(t, router, validBody)

	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Оновлена"},
			{name: "text", value: "Новий текст"},
			{name: "hero", value: "true"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPut,
		"/api/admin/news/"+slug, body, contentType)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var article map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &article))
	assert.Equal(t, true, article["hero"])
	require.Len(t, repo.Items, 1)
	for _, item := range repo.Items {
		assert.True(t, item.Hero, "the hero form field must reach the stored article")
	}
}

func TestAdminCreate_InvalidHeroField_Rejected(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Некоректний герой"},
			{name: "hero", value: "yes"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Equal(t, "Invalid input", decodeError(t, rec.Body.Bytes()).Error.Message)
	assert.Zero(t, stub.createCalls, "an invalid hero boolean must not reach the service")
}

func TestNewsRequest_ToInput_MapsHero(t *testing.T) {
	req := dto.NewsRequest{Category: "Економіка", Title: "Герой", Hero: true}

	raw, err := json.Marshal(req)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Contains(t, decoded, "hero", `the hero flag must serialize as "hero"`)
	assert.Equal(t, true, decoded["hero"])

	input := req.ToInput()

	assert.True(t, input.Hero,
		"the request hero flag must reach the service input")
}

func TestNewsToResponse_ContainsHero(t *testing.T) {
	resp := dto.NewsToResponse(&models.News{
		Category: models.CategoryEconomics,
		Title:    "Герой",
		Hero:     true,
	})

	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Contains(t, decoded, "hero", "admin responses must expose hero")
	assert.Equal(t, true, decoded["hero"])
}

func TestNewsToPublicResponse_ContainsHero(t *testing.T) {
	resp := dto.NewsToPublicResponse(&models.News{
		Slug:     "hero-article",
		Category: models.CategoryEconomics,
		Title:    "Герой",
		Hero:     true,
	})

	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Contains(t, decoded, "hero", "public list items must expose hero")
	assert.Equal(t, true, decoded["hero"])
}

func TestNewsToPublicDetailResponse_ContainsHero(t *testing.T) {
	resp := dto.NewsToPublicDetailResponse(&models.News{
		Slug:     "hero-article",
		Category: models.CategoryEconomics,
		Title:    "Герой",
		Hero:     true,
	})

	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(raw, &decoded))
	require.Contains(t, decoded, "hero", "public detail must expose hero")
	assert.Equal(t, true, decoded["hero"])
}

// --- Featured removal: no "featured" key in admin or public JSON ---
// The "featured" flag, its JSON/multipart fields and response keys are gone.

func TestAdminResponses_OmitFeatured(t *testing.T) {
	router, _ := setupRouter(t)
	slug := createArticle(t, router, validBody)

	for _, rec := range []*httptest.ResponseRecorder{
		doRequest(t, router, http.MethodPost, "/api/admin/news",
			`{"category":"Економіка","title":"Уряд схвалив новий бюджет","text":"Повний текст","slug":"druha-stattia"}`),
		doRequest(t, router, http.MethodGet, "/api/admin/news", ""),
		doRequest(t, router, http.MethodGet, "/api/admin/news/"+slug, ""),
	} {
		require.True(t, rec.Code == http.StatusCreated || rec.Code == http.StatusOK, rec.Body.String())
		assert.NotContains(t, rec.Body.String(), `"featured"`,
			"admin JSON must not expose the removed featured flag")
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &decoded))
		if items, ok := decoded["items"].([]any); ok {
			for _, item := range items {
				if m, ok := item.(map[string]any); ok {
					assert.NotContains(t, m, "featured")
				}
			}
		} else {
			assert.NotContains(t, decoded, "featured")
		}
	}
}

func TestAdminCreate_MultipartOmitsFeatured(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Без featured"},
			{name: "text", value: "Повний текст"},
			{name: "main_event", value: "true"},
			{name: "hero", value: "true"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)
	assert.NotContains(t, rec.Body.String(), `"featured"`,
		"multipart admin responses must not expose the removed featured flag")
	var decoded map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &decoded))
	assert.NotContains(t, decoded, "featured")
}

func TestNewsRequest_ToInput_OmitsFeatured(t *testing.T) {
	req := dto.NewsRequest{Category: "Економіка", Title: "Без featured"}

	raw, err := json.Marshal(req)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), `"featured"`,
		`the request payload must not serialize a "featured" key`)

	input := req.ToInput()
	_ = input
}

func TestNewsToResponse_OmitsFeatured(t *testing.T) {
	for _, resp := range []any{
		dto.NewsToResponse(&models.News{Category: models.CategoryEconomics, Title: "Без featured"}),
		dto.NewsToPublicResponse(&models.News{Slug: "plain", Category: models.CategoryEconomics, Title: "Без featured"}),
		dto.NewsToPublicDetailResponse(&models.News{Slug: "plain", Category: models.CategoryEconomics, Title: "Без featured"}),
	} {
		raw, err := json.Marshal(resp)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), `"featured"`,
			"response payloads must not expose the removed featured flag")
	}
}

// --- Scheduled publication: publish_at in admin JSON and multipart requests ---

// decodeAdminArticle decodes one admin article response object.
func decodeAdminArticle(t *testing.T, body []byte) map[string]any {
	t.Helper()

	var article map[string]any
	require.NoError(t, json.Unmarshal(body, &article))

	return article
}

// responsePublishAt parses the RFC 3339 publish_at field of an admin response.
func responsePublishAt(t *testing.T, article map[string]any) time.Time {
	t.Helper()

	raw, ok := article["publish_at"]
	require.True(t, ok, "admin responses must include publish_at")
	text, ok := raw.(string)
	require.True(t, ok, "publish_at must serialize as an RFC 3339 string, got %v", raw)
	parsed, err := time.Parse(time.RFC3339, text)
	require.NoError(t, err, "publish_at %q must be RFC 3339", text)

	return parsed
}

func TestCreate_JSONPublishAtReachesServiceAndResponse(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	planned := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	body := fmt.Sprintf(
		`{"category":"Економіка","title":"Запланована стаття","text":"Повний текст","publish_at":%q}`,
		planned.Format(time.RFC3339),
	)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news", body)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1, "the request must reach the service")
	require.NotNil(t, stub.creates[0].PublishAt, "publish_at must be mapped into the service input")
	assert.True(t, stub.creates[0].PublishAt.Equal(planned))
	got := responsePublishAt(t, decodeAdminArticle(t, rec.Body.Bytes()))
	assert.True(t, got.Equal(planned), "publish_at must come back in the response")
}

func TestCreate_JSONNullAndMissingPublishAtAreNull(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{
			name: "explicit null",
			body: `{"category":"Економіка","title":"Без розкладу","text":"Повний текст","publish_at":null}`,
		},
		{
			name: "missing key",
			body: `{"category":"Економіка","title":"Без розкладу","text":"Повний текст"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, _ := setupRouter(t)

			rec := doRequest(t, router, http.MethodPost, "/api/admin/news", tt.body)

			require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
			article := decodeAdminArticle(t, rec.Body.Bytes())
			value, ok := article["publish_at"]
			require.True(t, ok, "admin responses must include a publish_at key")
			assert.Nil(t, value, "an unscheduled article has no publish_at")
		})
	}
}

func TestCreate_MalformedJSONPublishAtReturns400(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	body := `{"category":"Економіка","title":"Некоректний розклад","text":"Повний текст","publish_at":"не дата"}`

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news", body)

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Zero(t, stub.createCalls, "a malformed publish_at must not reach the service")
}

func TestAdminCreate_MultipartPublishAtReachesServiceAndResponse(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	planned := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Запланована мультипарт стаття"},
			{name: "text", value: "Повний текст"},
			{name: "publish_at", value: planned.Format(time.RFC3339)},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1, "the multipart request must reach the service")
	require.NotNil(t, stub.creates[0].PublishAt, "the publish_at form field must be parsed")
	assert.True(t, stub.creates[0].PublishAt.Equal(planned))
	got := responsePublishAt(t, decodeAdminArticle(t, rec.Body.Bytes()))
	assert.True(t, got.Equal(planned), "publish_at must come back in the multipart response")
}

func TestAdminCreate_MultipartMalformedPublishAtReturns400(t *testing.T) {
	router, stub := setupRecordingRouter(t)
	body, contentType := buildMultipartBody(t,
		[]multipartField{
			{name: "category", value: "Економіка"},
			{name: "title", value: "Некоректний мультипарт розклад"},
			{name: "text", value: "Повний текст"},
			{name: "publish_at", value: "не дата"},
		},
		nil,
	)

	rec := doMultipartRequest(t, router, http.MethodPost, "/api/admin/news", body, contentType)

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Zero(t, stub.createCalls, "a malformed publish_at must not reach the service")
}

// --- SEO tags and photo credits ---

func TestNewsSEO_CreateJSONMapsFieldsToService(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news", seoCreateBody)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)
	input := stub.creates[0]
	assert.Equal(t, "Короткий SEO опис", input.MetaDescription)
	assert.Equal(t, []string{"Технології", "Космос"}, input.Tags)
	assert.Equal(t, "Підпис обкладинки", input.CoverCaption)
	assert.Equal(t, "Автор обкладинки", input.CoverAuthor)
	assert.Equal(t, []service.ImageInput{
		{URL: "https://example.com/first.jpg", Caption: "Перше фото", Author: "Перший автор"},
		{URL: "https://example.com/second.jpg"},
	}, input.Images)
}

func TestNewsSEO_UpdateJSONMapsFieldsToService(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	rec := doRequest(t, router, http.MethodPut, "/api/admin/news/"+r2ArticleSlug,
		`{"category":"Економіка","title":"Оновлена SEO стаття","text":"Новий текст",`+
			`"meta_description":"Новий SEO опис",`+
			`"tags":["Наука"],`+
			`"cover_caption":"Новий підпис","cover_author":"Новий автор",`+
			`"images":[{"url":"https://example.com/kept.jpg","caption":"Збережене","author":"Автор"}]}`)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Len(t, stub.updates, 1)
	input := stub.updates[0]
	assert.Equal(t, "Новий SEO опис", input.MetaDescription)
	assert.Equal(t, []string{"Наука"}, input.Tags)
	assert.Equal(t, "Новий підпис", input.CoverCaption)
	assert.Equal(t, "Новий автор", input.CoverAuthor)
	assert.Equal(t, []service.ImageInput{
		{URL: "https://example.com/kept.jpg", Caption: "Збережене", Author: "Автор"},
	}, input.Images)
}

func TestNewsSEO_MissingImagesKeyKeepsNil(t *testing.T) {
	router, stub := setupRecordingRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news",
		`{"category":"Економіка","title":"Без нових фото","text":"Текст",`+
			`"meta_description":"Опис без фото"}`)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.Len(t, stub.creates, 1)
	assert.Nil(t, stub.creates[0].Images,
		"a request without an images key must keep the current images")
}

func TestNewsSEO_AdminCreateResponseExposesFields(t *testing.T) {
	router, _ := setupRecordingRouter(t)

	rec := doRequest(t, router, http.MethodPost, "/api/admin/news", seoCreateBody)

	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	article := decodeAdminArticle(t, rec.Body.Bytes())
	assert.Equal(t, "Короткий SEO опис", article["meta_description"])
	assert.Equal(t, []any{"Технології", "Космос"}, article["tags"])
	assert.Equal(t, "Підпис обкладинки", article["cover_caption"])
	assert.Equal(t, "Автор обкладинки", article["cover_author"])
	assert.Equal(t, []any{
		map[string]any{"url": "https://example.com/first.jpg", "caption": "Перше фото", "author": "Перший автор"},
		map[string]any{"url": "https://example.com/second.jpg", "caption": "", "author": ""},
	}, article["images"])
}

func TestNewsSEO_AdminDetailResponseExposesFields(t *testing.T) {
	router, repo := setupRouter(t)
	slug := createArticle(t, router, validBody)
	for _, item := range repo.Items {
		item.MetaDescription = "SEO з бази"
		item.Tags = []string{"Регіон", "Спорт"}
		item.Media.Cover.Caption = "Підпис з бази"
		item.Media.Cover.Author = "Автор з бази"
		item.Media.Images = testsupport.Photos([]string{"https://example.com/base.jpg"}, []string{"Підпис фото з бази"}, []string{"Автор фото з бази"})
	}

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	article := decodeAdminArticle(t, rec.Body.Bytes())
	assert.Equal(t, "SEO з бази", article["meta_description"])
	assert.Equal(t, []any{"Регіон", "Спорт"}, article["tags"])
	assert.Equal(t, "Підпис з бази", article["cover_caption"])
	assert.Equal(t, "Автор з бази", article["cover_author"])
	assert.Equal(t, []any{
		map[string]any{"url": "https://example.com/base.jpg", "caption": "Підпис фото з бази", "author": "Автор фото з бази"},
	}, article["images"])
}

func TestNewsSEO_PublicDetailResponseExposesFields(t *testing.T) {
	router, repo := setupPublicRouter(t)
	slug := createArticle(t, router, publishedBody)
	for _, item := range repo.Items {
		if item.Slug == slug {
			item.MetaDescription = "SEO для читача"
			item.Tags = []string{"Технології", "NASA"}
			item.Media.Cover.Caption = "Обкладинка для читача"
			item.Media.Cover.Author = "Автор для читача"
			item.Media.Images = testsupport.Photos([]string{"https://example.com/public.jpg"}, []string{"Підпис для читача"}, []string{"Фото для читача"})
		}
	}

	rec := doRequest(t, router, http.MethodGet, "/api/news/"+slug, "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	detail := decodePublicDetail(t, rec.Body.Bytes())
	assert.Equal(t, "SEO для читача", detail["meta_description"])
	assert.Equal(t, []any{"Технології", "NASA"}, detail["tags"])
	assert.Equal(t, "Обкладинка для читача", detail["cover_caption"])
	assert.Equal(t, "Автор для читача", detail["cover_author"])
	assert.Equal(t, []any{
		map[string]any{"url": "https://example.com/public.jpg", "caption": "Підпис для читача", "author": "Фото для читача"},
	}, detail["images"])
}

func TestNewsSEO_AdminAndPublicResponsesDefaultToEmptyArrays(t *testing.T) {
	tests := []struct {
		name    string
		payload any
	}{
		{"admin", dto.NewsToResponse(&models.News{})},
		{"public", dto.NewsToPublicDetailResponse(&models.News{})},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw, err := json.Marshal(tt.payload)
			require.NoError(t, err)

			var decoded map[string]any
			require.NoError(t, json.Unmarshal(raw, &decoded))
			for _, key := range []string{"meta_description", "cover_caption", "cover_author"} {
				require.Contains(t, decoded, key, "%s response must expose %s", tt.name, key)
				assert.Equal(t, "", decoded[key])
			}
			for _, key := range []string{"tags", "images"} {
				require.Contains(t, decoded, key, "%s response must expose %s", tt.name, key)
				assert.Equal(t, []any{}, decoded[key], "%s %s must be an empty array", tt.name, key)
			}
		})
	}
}

func TestNewsSEO_SaveTranslationMapsFieldsToService(t *testing.T) {
	svc := newTranslationRecordingService()
	router := setupTranslationRouter(t, svc)
	body := `{"title":"Перекладений заголовок","description":"Перекладений опис",` +
		`"text":"Перекладений текст","meta_description":"SEO переклад",` +
		`"tags":["Технології","Космос"],"cover_caption":"Підпис обкладинки",` +
		`"image_captions":["Підпис першого","Підпис другого"]}`

	rec := doRequest(t, router, http.MethodPut, "/api/admin/news/article/translations/ru", body)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, 1, svc.saveCalls)
	assert.Equal(t, models.TranslationText{
		Title:           "Перекладений заголовок",
		Description:     "Перекладений опис",
		Text:            "Перекладений текст",
		MetaDescription: "SEO переклад",
		Tags:            []string{"Технології", "Космос"},
		CoverCaption:    "Підпис обкладинки",
		ImageCaptions:   []string{"Підпис першого", "Підпис другого"},
	}, svc.lastText)
}

func TestNewsSEO_AdminTranslationResponseExposesFields(t *testing.T) {
	svc := newTranslationRecordingService()
	translation := svc.article.Translations[models.LangRU]
	translation.MetaDescription = "SEO переклад"
	translation.Tags = []string{"Технології", "Космос"}
	translation.CoverCaption = "Підпис обкладинки"
	translation.ImageCaptions = []string{"Підпис першого", "Підпис другого"}
	router := setupTranslationRouter(t, svc)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news/article", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var payload map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	translations, ok := payload["translations"].(map[string]any)
	require.True(t, ok, "admin detail must carry translations, got %v", payload["translations"])
	ru, ok := translations["ru"].(map[string]any)
	require.True(t, ok, "the ru translation must be present")
	assert.Equal(t, "SEO переклад", ru["meta_description"])
	assert.Equal(t, []any{"Технології", "Космос"}, ru["tags"])
	assert.Equal(t, "Підпис обкладинки", ru["cover_caption"])
	assert.Equal(t, []any{"Підпис першого", "Підпис другого"}, ru["image_captions"])
}

func TestNewsSEO_AdminTranslationResponseDefaultsToEmptyArrays(t *testing.T) {
	svc := newTranslationRecordingService()
	router := setupTranslationRouter(t, svc)

	rec := doRequest(t, router, http.MethodGet, "/api/admin/news/article", "")

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var payload map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	translations, ok := payload["translations"].(map[string]any)
	require.True(t, ok, "admin detail must carry translations, got %v", payload["translations"])
	ru, ok := translations["ru"].(map[string]any)
	require.True(t, ok, "the ru translation must be present")
	assert.Equal(t, []any{}, ru["tags"])
	assert.Equal(t, []any{}, ru["image_captions"])
}

// --- Translations ---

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

// --- Rich text and the video caption ---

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
	video := &models.Video{Kind: models.VideoKindFile, URL: "https://cdn.example.com/videos/a.mp4", Caption: "Підпис"}

	got := dto.VideoToResponse(video)

	require.NotNil(t, got)
	assert.Equal(t, "Підпис", got.Caption)
	assert.Nil(t, dto.VideoToResponse(nil))
}

func TestPublicDetail_VideoCaption(t *testing.T) {
	tests := []struct {
		name    string
		video   *models.Video
		caption string
	}{
		{"uploaded", &models.Video{Kind: models.VideoKindFile, URL: "https://cdn.example.com/videos/a.mp4", Caption: "Підпис"}, "Підпис"},
		{"embed", &models.Video{Kind: models.VideoKindEmbed, URL: "https://player.vimeo.com/video/123456789", Caption: "Підпис"}, "Підпис"},
		{"empty caption", &models.Video{Kind: models.VideoKindEmbed, URL: "https://player.vimeo.com/video/123456789"}, ""},
		{"no video", nil, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			router, repo := setupPublicRouter(t)
			slug := createArticle(t, router, publishedBody)
			for _, item := range repo.Items {
				item.Media.Video = tt.video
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
	svc.article.Media.Video = &models.Video{
		Kind: models.VideoKindEmbed, URL: "https://player.vimeo.com/video/123456789", Caption: "Підпис оригіналу",
	}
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

// --- Browser tab title ---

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

// --- Article author ---

func TestAuthor_AdminJSONAndMultipartReachService(t *testing.T) {
	const author = "Олена Петренко"
	cases := []struct {
		name      string
		method    string
		path      string
		multipart bool
		status    int
	}{
		{"JSON create", http.MethodPost, "/api/admin/news", false, http.StatusCreated},
		{"JSON update", http.MethodPut, "/api/admin/news/" + r2ArticleSlug, false, http.StatusOK},
		{"multipart create", http.MethodPost, "/api/admin/news", true, http.StatusCreated},
		{"multipart update", http.MethodPut, "/api/admin/news/" + r2ArticleSlug, true, http.StatusOK},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			router, stub := setupRecordingRouter(t)

			var rec *httptest.ResponseRecorder
			if tc.multipart {
				body, contentType := buildMultipartBody(t, []multipartField{
					{name: "category", value: "Економіка"},
					{name: "title", value: "Стаття"},
					{name: "text", value: "Текст"},
					{name: "author", value: author},
				}, nil)
				rec = doMultipartRequest(t, router, tc.method, tc.path, body, contentType)
			} else {
				rec = doRequest(t, router, tc.method, tc.path,
					`{"category":"Економіка","title":"Стаття","text":"Текст","author":"`+author+`"}`)
			}

			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			inputs := append(stub.creates, stub.updates...)
			require.Len(t, inputs, 1)
			assert.Equal(t, author, inputs[0].Author)
			assert.Equal(t, author, decodeAdminArticle(t, rec.Body.Bytes())["author"])
		})
	}
}

func TestAuthor_DetailResponsesExposeItAndListsDoNot(t *testing.T) {
	router, _ := setupPublicRouter(t)
	slug := createArticle(t, router,
		`{"category":"Економіка","title":"Авторська","text":"Текст","status":"published",`+
			`"meta_description":"Опис","author":"  Олена Петренко  "}`)

	admin := doRequest(t, router, http.MethodGet, "/api/admin/news/"+slug, "")
	require.Equal(t, http.StatusOK, admin.Code, admin.Body.String())
	assert.Equal(t, "Олена Петренко", decodeAdminArticle(t, admin.Body.Bytes())["author"])

	detail := doRequest(t, router, http.MethodGet, "/api/news/"+slug, "")
	require.Equal(t, http.StatusOK, detail.Code, detail.Body.String())
	assert.Equal(t, "Олена Петренко", decodePublicDetail(t, detail.Body.Bytes())["author"])

	list := doRequest(t, router, http.MethodGet, "/api/news", "")
	require.Equal(t, http.StatusOK, list.Code, list.Body.String())
	assert.Contains(t, list.Body.String(), slug)
	assert.NotContains(t, list.Body.String(), "Олена Петренко")
}
