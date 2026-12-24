package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	newsrepo "github.com/maxaixs/mandat/backend/internal/repository/postgres"
	"github.com/maxaixs/mandat/backend/internal/richtext"
	"github.com/maxaixs/mandat/backend/internal/testsupport"
	"github.com/maxaixs/mandat/backend/internal/transport/http/site"
	"github.com/maxaixs/mandat/backend/migrations"
	pgdb "github.com/maxaixs/mandat/backend/pkg/database/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Integration tests run only when DATABASE_URL points at a real PostgreSQL
// (docker compose up -d db); otherwise they skip.

func databaseURL() string { return os.Getenv("DATABASE_URL") }

// testDBConfig parses the test DATABASE_URL into pool parameters.
func testDBConfig(t *testing.T) pgdb.DBConfig {
	t.Helper()
	if databaseURL() == "" {
		t.Skip("DATABASE_URL not set; skipping PostgreSQL integration test")
	}

	raw, err := url.Parse(databaseURL())
	require.NoError(t, err)

	password, _ := raw.User.Password()
	port, err := strconv.Atoi(raw.Port())
	if err != nil {
		t.Fatalf("parse DATABASE_URL port: %v", err)
	}

	sslmode := raw.Query().Get("sslmode")
	if sslmode == "" {
		sslmode = "disable"
	}

	return pgdb.DBConfig{
		Host:     raw.Hostname(),
		Port:     port,
		User:     raw.User.Username(),
		Password: password,
		Database: strings.TrimPrefix(raw.Path, "/"),
		SSLMode:  sslmode,
	}
}

func setupPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dbCfg := testDBConfig(t)

	ctx := context.Background()
	pool, err := pgdb.NewPool(ctx, dbCfg)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	require.NoError(t, pgdb.Migrate(ctx, pool, migrations.FS))

	// CASCADE is required by news_viewers.news_id -> news(id).
	_, err = pool.Exec(ctx, "TRUNCATE news CASCADE")
	require.NoError(t, err)

	return pool
}

func setupRepo(t *testing.T) *newsrepo.NewsRepo {
	t.Helper()

	return newsrepo.NewNewsRepo(setupPool(t))
}

func draftNews(slug string) *models.News {
	now := time.Now().UTC()
	return &models.News{
		ID:          uuid.New(),
		Slug:        slug,
		Category:    models.CategoryRegional,
		Title:       "Тестовий заголовок",
		Description: "Короткий опис",
		Text:        "Повний текст",
		TextFormat:  models.TextFormatPlain,
		Language:    "ua",
		Status:      models.StatusDraft,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

func newsFixture(slug string, status models.Status, timestamp time.Time) *models.News {
	news := draftNews(slug)
	news.Status = status
	news.CreatedAt = timestamp
	news.UpdatedAt = timestamp
	if status == models.StatusPublished {
		news.PublishedAt = &timestamp
	}

	return news
}

func publishedNews(slug string, publishedAt time.Time) *models.News {
	return newsFixture(slug, models.StatusPublished, publishedAt)
}

func publishedMainEventIDs(t *testing.T, repo *newsrepo.NewsRepo) []uuid.UUID {
	t.Helper()

	items, err := repo.ListPublished(context.Background(), models.ListFilter{Limit: 100})
	require.NoError(t, err)

	var ids []uuid.UUID
	for _, item := range items {
		if item.MainEvent {
			ids = append(ids, item.ID)
		}
	}

	return ids
}

func requireSinglePublishedMainEvent(t *testing.T, repo *newsrepo.NewsRepo, wantID uuid.UUID) {
	t.Helper()

	ids := publishedMainEventIDs(t, repo)
	require.Len(t, ids, 1, "exactly one published article may remain the main event")
	assert.Equal(t, wantID, ids[0])
}

// pgUniqueViolationCode is the PostgreSQL SQLSTATE for unique constraint violations.
const pgUniqueViolationCode = "23505"

// pgCheckViolationCode is the PostgreSQL SQLSTATE for CHECK constraint violations.
const pgCheckViolationCode = "23514"

// newsCategoryCheckConstraint guards the fixed rubric list at the database layer.
const newsCategoryCheckConstraint = "news_category_check"

// indexNewsSinglePublishedMainEventPerCategory is the partial unique index that
// enforces one published main event per category.
const indexNewsSinglePublishedMainEventPerCategory = "idx_news_single_published_main_event_per_category"

func publishedMainEventIDsInCategory(
	t *testing.T,
	repo *newsrepo.NewsRepo,
	category models.Category,
) []uuid.UUID {
	t.Helper()

	items, err := repo.ListPublished(context.Background(), models.ListFilter{
		Category: &category,
		Limit:    100,
	})
	require.NoError(t, err)

	var ids []uuid.UUID
	for _, item := range items {
		if item.MainEvent {
			ids = append(ids, item.ID)
		}
	}

	return ids
}

// insertPublishedMainEventRaw seeds a row with raw SQL, bypassing the repository
// rotation. Needed while fixtures must hold mains in several categories at once.
func insertPublishedMainEventRaw(
	ctx context.Context,
	pool *pgxpool.Pool,
	news *models.News,
) error {
	query := `INSERT INTO news
		(id, slug, category, title, description, text, language, status,
		main_event, cover_url, published_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`

	_, err := pool.Exec(ctx, query,
		news.ID, news.Slug, news.Category, news.Title, news.Description, news.Text,
		news.Language, news.Status, news.MainEvent, news.Media.Cover.URL, news.PublishedAt,
		news.CreatedAt, news.UpdatedAt,
	)

	return err
}

func TestNewsRepo_CreateAndGetByID(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	news := draftNews("uryad-skhalyv-biudzhet")
	news.Media.Cover.URL = "https://example.com/cover.jpg"
	require.NoError(t, repo.Create(ctx, news))

	assert.NotZero(t, news.ID)
	assert.False(t, news.CreatedAt.IsZero())
	assert.False(t, news.UpdatedAt.IsZero())

	got, err := repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.Equal(t, news.ID, got.ID)
	assert.Equal(t, "uryad-skhalyv-biudzhet", got.Slug)

	bySlug, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, news.ID, bySlug.ID)
	assert.Equal(t, models.CategoryRegional, got.Category)
	assert.Equal(t, "Тестовий заголовок", got.Title)
	assert.Equal(t, "Короткий опис", got.Description)
	assert.Equal(t, "<p>Повний текст</p>", got.Text)
	assert.Equal(t, "ua", got.Language)
	assert.Equal(t, models.StatusDraft, got.Status)
	assert.Equal(t, int64(0), got.Views)
	assert.Equal(t, "https://example.com/cover.jpg", got.Media.Cover.URL)
	assert.Nil(t, got.PublishedAt)
}

func TestNewsRepo_Create_NewRubricsPassCategoryCheck(t *testing.T) {
	tests := []struct {
		name     string
		category models.Category
		slug     string
	}{
		{"politics", models.CategoryPolitics, "category-politics"},
		{"regional", models.CategoryRegional, "category-regional"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := setupRepo(t)
			ctx := context.Background()

			news := draftNews(tt.slug)
			news.Category = tt.category

			require.NoError(t, repo.Create(ctx, news),
				"the 00010 CHECK must accept the %q rubric", tt.category)

			got, err := repo.GetByID(ctx, news.ID)
			require.NoError(t, err)
			assert.Equal(t, tt.category, got.Category,
				"the stored article must keep the new rubric")
		})
	}
}

func TestNewsRepo_Create_UnknownRubricViolatesCategoryCheck(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	news := draftNews("category-fantastika")
	news.Category = models.Category("Фантастика")

	err := repo.Create(ctx, news)
	require.Error(t, err, "the 00010 CHECK must reject an unknown rubric")

	var pgErr *pgconn.PgError
	require.True(t, errors.As(err, &pgErr), "expected a PostgreSQL error, got %v", err)
	assert.Equal(t, pgCheckViolationCode, pgErr.Code)
	assert.Equal(t, newsCategoryCheckConstraint, pgErr.ConstraintName,
		"the rubric must be rejected by news_category_check")

	_, err = repo.GetBySlug(ctx, news.Slug)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound),
		"the rejected insert must not leave a row behind, got %v", err)
}

func TestNewsRepo_Create_RemovedNewsRubricViolatesCategoryCheck(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	news := draftNews("category-news-removed")
	news.Category = models.Category("Новини")

	err := repo.Create(ctx, news)
	require.Error(t, err, "the 00019 CHECK must reject the removed «Новини» rubric")

	var pgErr *pgconn.PgError
	require.True(t, errors.As(err, &pgErr), "expected a PostgreSQL error, got %v", err)
	assert.Equal(t, pgCheckViolationCode, pgErr.Code)
	assert.Equal(t, newsCategoryCheckConstraint, pgErr.ConstraintName,
		"the removed rubric must be rejected by news_category_check")

	_, err = repo.GetBySlug(ctx, news.Slug)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound),
		"the rejected insert must not leave a row behind, got %v", err)
}

func TestNewsRepo_MainEventRoundTrip(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	news := draftNews("main-event-round-trip")
	news.MainEvent = true
	require.NoError(t, repo.Create(ctx, news))

	got, err := repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.True(t, got.MainEvent, "create must persist main_event")

	news.MainEvent = false
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.False(t, got.MainEvent, "update must persist clearing main_event")

	news.MainEvent = true
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.True(t, got.MainEvent, "update must persist setting main_event")
}

func TestNewsRepo_Create_DuplicateSlug(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	require.NoError(t, repo.Create(ctx, draftNews("same-slug")))
	err := repo.Create(ctx, draftNews("same-slug"))

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrConflict), "expected ErrConflict, got %v", err)
}

func TestNewsRepo_Create_PublishedMainEventReplacesPrevious(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.October, 30, 12, 0, 0, 0, time.UTC)

	previous := publishedNews("previous-main-event", base)
	previous.MainEvent = true
	require.NoError(t, repo.Create(ctx, previous))

	replacement := publishedNews("replacement-main-event", base.Add(time.Hour))
	replacement.MainEvent = true
	require.NoError(t, repo.Create(ctx, replacement))

	requireSinglePublishedMainEvent(t, repo, replacement.ID)
}

func requireConcurrentMainEventWrites(
	t *testing.T,
	repo *newsrepo.NewsRepo,
	write func(context.Context, *models.News) error,
	items ...*models.News,
) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	start := make(chan struct{})
	results := make(chan error, len(items))
	for _, news := range items {
		go func(news *models.News) {
			<-start
			results <- write(ctx, news)
		}(news)
	}
	close(start)

	for i := range items {
		require.NoError(t, <-results, "concurrent published main-event write %d", i+1)
	}

	ids := publishedMainEventIDs(t, repo)
	require.Len(t, ids, 1, "concurrent transfers must leave exactly one published main-event row")
	assert.Contains(t, []uuid.UUID{items[0].ID, items[1].ID}, ids[0])
}

func TestNewsRepo_Create_ConcurrentPublishedMainEvent(t *testing.T) {
	repo := setupRepo(t)
	base := time.Date(2026, time.October, 30, 12, 0, 0, 0, time.UTC)

	first := publishedNews("concurrent-main-event-create-a", base)
	first.MainEvent = true
	second := publishedNews("concurrent-main-event-create-b", base.Add(time.Minute))
	second.MainEvent = true

	requireConcurrentMainEventWrites(t, repo, repo.Create, first, second)
}

func TestNewsRepo_Update_ConcurrentPublishedMainEvent(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.October, 30, 12, 0, 0, 0, time.UTC)

	first := publishedNews("concurrent-main-event-update-a", base)
	second := publishedNews("concurrent-main-event-update-b", base.Add(time.Minute))
	require.NoError(t, repo.Create(ctx, first))
	require.NoError(t, repo.Create(ctx, second))

	first.MainEvent = true
	second.MainEvent = true
	requireConcurrentMainEventWrites(t, repo, repo.Update, first, second)
}

func TestNewsRepo_PublishedMainEvent_DuplicateSlugRollsBack(t *testing.T) {
	tests := []struct {
		name string
		run  func(context.Context, *newsrepo.NewsRepo, *models.News, string) error
	}{
		{
			name: "create",
			run: func(ctx context.Context, repo *newsrepo.NewsRepo, candidate *models.News, conflictSlug string) error {
				attempted := publishedNews(conflictSlug, *candidate.PublishedAt)
				attempted.MainEvent = true
				return repo.Create(ctx, attempted)
			},
		},
		{
			name: "update",
			run: func(ctx context.Context, repo *newsrepo.NewsRepo, candidate *models.News, conflictSlug string) error {
				candidate.Slug = conflictSlug
				candidate.MainEvent = true
				return repo.Update(ctx, candidate)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := setupRepo(t)
			ctx := context.Background()
			base := time.Date(2026, time.October, 30, 12, 0, 0, 0, time.UTC)

			previous := publishedNews("previous-main-event", base)
			previous.MainEvent = true
			require.NoError(t, repo.Create(ctx, previous))

			conflict := newsFixture("occupied-main-event-slug", models.StatusDraft, base.Add(time.Hour))
			require.NoError(t, repo.Create(ctx, conflict))

			candidate := publishedNews("candidate-main-event-slug", base.Add(2*time.Hour))
			require.NoError(t, repo.Create(ctx, candidate))

			err := tt.run(ctx, repo, candidate, conflict.Slug)
			require.Error(t, err)
			assert.True(t, errors.Is(err, errs.ErrConflict), "expected ErrConflict, got %v", err)
			requireSinglePublishedMainEvent(t, repo, previous.ID)
		})
	}
}

func TestNewsRepo_Create_HostileStringsRoundTrip(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	hostile := draftNews("hostile'--slug")
	hostile.Title = `'); DROP TABLE news;--`
	require.NoError(t, repo.Create(ctx, hostile))

	got, err := repo.GetByID(ctx, hostile.ID)
	require.NoError(t, err)
	assert.Equal(t, `'); DROP TABLE news;--`, got.Title)
	assert.Equal(t, "hostile'--slug", got.Slug)

	// Table must still exist and be queryable.
	_, err = repo.List(ctx, models.ListFilter{Limit: 20})
	require.NoError(t, err)
}

func TestNewsRepo_GetByID_NotFound(t *testing.T) {
	repo := setupRepo(t)

	_, err := repo.GetByID(context.Background(), uuid.New())

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
}

func TestNewsRepo_GetBySlug_NotFound(t *testing.T) {
	repo := setupRepo(t)

	_, err := repo.GetBySlug(context.Background(), "missing-article")

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
}

func TestNewsRepo_List_PaginationAndFilter(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	published := models.StatusPublished
	for i, slug := range []string{"a1", "a2", "a3", "d1", "d2"} {
		n := draftNews(slug)
		if i < 3 {
			n.Status = models.StatusPublished
		}
		require.NoError(t, repo.Create(ctx, n))
	}

	items, err := repo.List(ctx, models.ListFilter{Limit: 2})
	require.NoError(t, err)
	assert.Len(t, items, 2)
	// Newest first: last created (d2) comes first.
	assert.Equal(t, "d2", items[0].Slug)
	assert.Equal(t, "d1", items[1].Slug)

	items, err = repo.List(ctx, models.ListFilter{Status: &published, Limit: 20})
	require.NoError(t, err)
	assert.Len(t, items, 3)

	items, err = repo.List(ctx, models.ListFilter{Limit: 2, Offset: 4})
	require.NoError(t, err)
	assert.Len(t, items, 1)
}

func TestNewsRepo_List_CategoryFilterAppliesBeforePagination(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.October, 1, 12, 0, 0, 0, time.UTC)

	sportPublished := publishedNews("list-category-sport-published", base.Add(2*time.Hour))
	sportPublished.Category = models.CategoryInsides
	sportDraft := newsFixture("list-category-sport-draft", models.StatusDraft, base.Add(time.Hour))
	sportDraft.Category = models.CategoryInsides

	// Newer non-Sport rows would fill the first page if Category were applied after LIMIT/OFFSET.
	for i := 1; i <= 3; i++ {
		other := publishedNews(
			fmt.Sprintf("list-category-other-%02d", i),
			base.Add(time.Duration(i+2)*time.Hour),
		)
		other.Category = models.CategoryRegional
		require.NoError(t, repo.Create(ctx, other))
	}
	require.NoError(t, repo.Create(ctx, sportDraft))
	require.NoError(t, repo.Create(ctx, sportPublished))

	sportCategory := models.CategoryInsides

	// Admin List does not restrict status, so Category-only returns both Sport rows.
	categoryOnly, err := repo.List(ctx, models.ListFilter{Category: &sportCategory, Limit: 20})
	require.NoError(t, err)
	require.Len(t, categoryOnly, 2, "Category-only List must include published and draft Sport rows")
	assert.Equal(t, "list-category-sport-published", categoryOnly[0].Slug)
	assert.Equal(t, "list-category-sport-draft", categoryOnly[1].Slug)
	assert.Equal(t, models.CategoryInsides, categoryOnly[0].Category)
	assert.Equal(t, models.CategoryInsides, categoryOnly[1].Category)

	published := models.StatusPublished
	publishedSport, err := repo.List(ctx, models.ListFilter{
		Status:   &published,
		Category: &sportCategory,
		Limit:    20,
	})
	require.NoError(t, err)
	require.Len(t, publishedSport, 1, "Status+Category List must exclude the Sport draft")
	assert.Equal(t, "list-category-sport-published", publishedSport[0].Slug)
	assert.Equal(t, models.CategoryInsides, publishedSport[0].Category)

	firstPage, err := repo.List(ctx, models.ListFilter{Category: &sportCategory, Limit: 1})
	require.NoError(t, err)
	require.Len(t, firstPage, 1, "page one must hold the newest Sport row, not a newer non-Sport row")
	assert.Equal(t, "list-category-sport-published", firstPage[0].Slug)

	secondPage, err := repo.List(ctx, models.ListFilter{Category: &sportCategory, Limit: 1, Offset: 1})
	require.NoError(t, err)
	require.Len(t, secondPage, 1, "page two must keep the category filter")
	assert.Equal(t, "list-category-sport-draft", secondPage[0].Slug)

	thirdPage, err := repo.List(ctx, models.ListFilter{Category: &sportCategory, Limit: 1, Offset: 2})
	require.NoError(t, err)
	assert.Empty(t, thirdPage)
}

func TestNewsRepo_ListPublished_ExcludesDraftsAndOrdersByPublishedAt(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	base := time.Date(2026, time.October, 1, 12, 0, 0, 0, time.UTC)

	olderPublication := draftNews("published-older")
	olderPublication.Status = models.StatusPublished
	olderPublishedAt := base.Add(-2 * time.Hour)
	olderPublication.PublishedAt = &olderPublishedAt
	// Deliberately the newest created_at: ordering must follow published_at.
	olderPublication.CreatedAt = base.Add(2 * time.Hour)
	olderPublication.UpdatedAt = base.Add(2 * time.Hour)

	newerPublication := draftNews("published-newer")
	newerPublication.Status = models.StatusPublished
	newerPublishedAt := base.Add(-1 * time.Hour)
	newerPublication.PublishedAt = &newerPublishedAt
	// Deliberately the oldest created_at: created_at ordering would invert the result.
	newerPublication.CreatedAt = base.Add(-2 * time.Hour)
	newerPublication.UpdatedAt = base.Add(-2 * time.Hour)

	draft := draftNews("draft-hidden")
	draft.CreatedAt = base.Add(3 * time.Hour)
	draft.UpdatedAt = base.Add(3 * time.Hour)

	for _, news := range []*models.News{draft, olderPublication, newerPublication} {
		require.NoError(t, repo.Create(ctx, news))
	}

	items, err := repo.ListPublished(ctx, models.ListFilter{Limit: 10})
	require.NoError(t, err)
	require.Len(t, items, 2, "drafts must not appear in the public list")
	assert.Equal(t, "published-newer", items[0].Slug, "newest publication must come first")
	assert.Equal(t, "published-older", items[1].Slug)
}

func TestNewsRepo_ListPublished_Pagination(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	base := time.Date(2026, time.October, 1, 12, 0, 0, 0, time.UTC)

	for i, slug := range []string{"first", "second"} {
		news := draftNews(slug)
		news.Status = models.StatusPublished
		publishedAt := base.Add(time.Duration(i) * time.Hour)
		news.PublishedAt = &publishedAt
		require.NoError(t, repo.Create(ctx, news))
	}

	firstPage, err := repo.ListPublished(ctx, models.ListFilter{Limit: 1})
	require.NoError(t, err)
	require.Len(t, firstPage, 1)
	assert.Equal(t, "second", firstPage[0].Slug)

	secondPage, err := repo.ListPublished(ctx, models.ListFilter{Limit: 1, Offset: 1})
	require.NoError(t, err)
	require.Len(t, secondPage, 1)
	assert.Equal(t, "first", secondPage[0].Slug)

	emptyPage, err := repo.ListPublished(ctx, models.ListFilter{Limit: 1, Offset: 2})
	require.NoError(t, err)
	assert.Empty(t, emptyPage)
}

func TestNewsRepo_ListPublished_PlainOrderIsChronological(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.October, 30, 12, 0, 0, 0, time.UTC)

	oldMain := publishedNews("plain-old-main", base.Add(-time.Hour))
	oldMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, oldMain))

	oldHero := publishedNews("plain-old-hero", base)
	oldHero.Hero = true
	require.NoError(t, repo.Create(ctx, oldHero))

	for i := 1; i <= 5; i++ {
		news := publishedNews(fmt.Sprintf("plain-regular-%02d", i), base.Add(time.Duration(i)*time.Minute))
		require.NoError(t, repo.Create(ctx, news))
	}

	items, err := repo.ListPublished(ctx, models.ListFilter{Limit: 20})
	require.NoError(t, err)
	require.Len(t, items, 7)

	actualSlugs := make([]string, 0, len(items))
	for _, item := range items {
		actualSlugs = append(actualSlugs, item.Slug)
	}
	assert.Equal(t, []string{
		"plain-regular-05",
		"plain-regular-04",
		"plain-regular-03",
		"plain-regular-02",
		"plain-regular-01",
		"plain-old-hero",
		"plain-old-main",
	}, actualSlugs, "without a category ListPublished must stay newest-first, ignoring hero and main event")
}

func TestNewsRepo_ListPublished_CategoryPutsMainEventFirst(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.October, 30, 12, 0, 0, 0, time.UTC)

	oldMain := publishedNews("category-old-main", base.Add(-time.Hour))
	oldMain.Category = models.CategoryInsides
	oldMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, oldMain))

	for i := 1; i <= 3; i++ {
		news := publishedNews(fmt.Sprintf("category-regular-%02d", i), base.Add(time.Duration(i)*time.Minute))
		news.Category = models.CategoryInsides
		require.NoError(t, repo.Create(ctx, news))
	}

	other := publishedNews("category-other-newest", base.Add(10*time.Hour))
	other.Category = models.CategoryRegional
	require.NoError(t, repo.Create(ctx, other))

	sport := models.CategoryInsides
	items, err := repo.ListPublished(ctx, models.ListFilter{Category: &sport, Limit: 20})
	require.NoError(t, err)
	require.Len(t, items, 4)

	actualSlugs := make([]string, 0, len(items))
	for _, item := range items {
		actualSlugs = append(actualSlugs, item.Slug)
	}
	assert.Equal(t, []string{
		"category-old-main",
		"category-regular-03",
		"category-regular-02",
		"category-regular-01",
	}, actualSlugs, "with a category the main event must lead, then newest first")
}

func TestNewsRepo_ListPublished_CategoryIgnoresHero(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.October, 30, 12, 0, 0, 0, time.UTC)

	oldHero := publishedNews("category-old-hero", base)
	oldHero.Category = models.CategoryInsides
	oldHero.Hero = true
	require.NoError(t, repo.Create(ctx, oldHero))

	newer := publishedNews("category-newer", base.Add(time.Hour))
	newer.Category = models.CategoryInsides
	require.NoError(t, repo.Create(ctx, newer))

	sport := models.CategoryInsides
	items, err := repo.ListPublished(ctx, models.ListFilter{Category: &sport, Limit: 20})
	require.NoError(t, err)
	require.Len(t, items, 2)
	assert.Equal(t, "category-newer", items[0].Slug, "hero must not affect ListPublished ordering")
	assert.Equal(t, "category-old-hero", items[1].Slug)
}

func TestNewsRepo_Update(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	news := draftNews("to-update")
	require.NoError(t, repo.Create(ctx, news))
	createdAt := news.CreatedAt

	time.Sleep(1100 * time.Millisecond) // TIMESTAMPTZ resolution guard

	news.Title = "Оновлений заголовок"
	news.Status = models.StatusPublished
	now := time.Now().UTC()
	news.PublishedAt = &now
	news.UpdatedAt = now
	require.NoError(t, repo.Update(ctx, news))

	got, err := repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.Equal(t, "Оновлений заголовок", got.Title)
	assert.Equal(t, models.StatusPublished, got.Status)
	require.NotNil(t, got.PublishedAt)
	assert.WithinDuration(t, createdAt, got.CreatedAt, time.Second, "CreatedAt must not change")
	assert.True(t, got.UpdatedAt.After(createdAt), "UpdatedAt must advance")
}

func TestNewsRepo_Update_PublishedMainEventReplacesPrevious(t *testing.T) {
	tests := []struct {
		name             string
		initialStatus    models.Status
		initialMainEvent bool
	}{
		{
			name:          "published article becomes the main event",
			initialStatus: models.StatusPublished,
		},
		{
			name:             "main-event draft is published",
			initialStatus:    models.StatusDraft,
			initialMainEvent: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := setupRepo(t)
			ctx := context.Background()
			base := time.Date(2026, time.October, 30, 12, 0, 0, 0, time.UTC)

			previous := publishedNews("previous-main-event", base)
			previous.MainEvent = true
			require.NoError(t, repo.Create(ctx, previous))

			target := newsFixture("update-main-event-target", tt.initialStatus, base.Add(time.Hour))
			target.MainEvent = tt.initialMainEvent
			require.NoError(t, repo.Create(ctx, target))
			requireSinglePublishedMainEvent(t, repo, previous.ID)

			target.Status = models.StatusPublished
			target.MainEvent = true
			target.UpdatedAt = base.Add(2 * time.Hour)
			if target.PublishedAt == nil {
				publishedAt := base.Add(2 * time.Hour)
				target.PublishedAt = &publishedAt
			}
			require.NoError(t, repo.Update(ctx, target))

			requireSinglePublishedMainEvent(t, repo, target.ID)
		})
	}
}

func TestNewsRepo_Update_PersistsUpdatedAt(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	news := draftNews("fresh-updated-at")
	require.NoError(t, repo.Create(ctx, news))
	createdAt := news.CreatedAt

	time.Sleep(1100 * time.Millisecond) // TIMESTAMPTZ resolution guard

	news.Title = "Змінений заголовок"
	news.UpdatedAt = time.Now().UTC()
	require.NoError(t, repo.Update(ctx, news))

	assert.True(t, news.UpdatedAt.After(createdAt),
		"UpdatedAt must advance, got %v (created at %v)", news.UpdatedAt, createdAt)

	got, err := repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.WithinDuration(t, news.UpdatedAt, got.UpdatedAt, time.Second,
		"the caller-supplied UpdatedAt must reach the database")
}

func TestNewsRepo_Update_NotFound(t *testing.T) {
	repo := setupRepo(t)

	news := draftNews("ghost")
	news.ID = uuid.New()
	err := repo.Update(context.Background(), news)

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
}

func TestNewsRepo_Delete(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	news := draftNews("to-delete")
	require.NoError(t, repo.Create(ctx, news))
	require.NoError(t, repo.Delete(ctx, news.ID))

	_, err := repo.GetByID(ctx, news.ID)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound))
}

func TestNewsRepo_Delete_NotFound(t *testing.T) {
	repo := setupRepo(t)

	err := repo.Delete(context.Background(), uuid.New())

	require.Error(t, err)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "expected ErrNewsNotFound, got %v", err)
}

func TestNewsRepo_ListPublished_CategoryFilterAppliesBeforePagination(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.October, 1, 12, 0, 0, 0, time.UTC)

	sport := publishedNews("sport-older", base)
	sport.Category = models.CategoryInsides
	require.NoError(t, repo.Create(ctx, sport))

	// More unrelated articles than a page holds, all newer than the Sport item.
	for i := 1; i <= 25; i++ {
		newer := publishedNews(fmt.Sprintf("international-newer-%02d", i), base.Add(time.Duration(i)*time.Hour))
		newer.Category = models.CategoryAnalytics
		require.NoError(t, repo.Create(ctx, newer))
	}

	sportCategory := models.CategoryInsides
	items, err := repo.ListPublished(ctx, models.ListFilter{
		Category: &sportCategory,
		Limit:    20,
	})
	require.NoError(t, err)
	require.Len(t, items, 1, "category filtering must happen before LIMIT/OFFSET")
	assert.Equal(t, "sport-older", items[0].Slug)
	assert.Equal(t, models.CategoryInsides, items[0].Category)

	unfiltered, err := repo.ListPublished(ctx, models.ListFilter{Limit: 20})
	require.NoError(t, err)
	require.Len(t, unfiltered, 20)
	for _, item := range unfiltered {
		assert.NotEqual(t, models.CategoryInsides, item.Category,
			"the older Sport article must not appear among newer unrelated articles")
	}
}

// TestMainEventPerCategory pins the future per-category main-event rule:
// one published main per category, not one globally.
func TestMainEventPerCategory(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 2, 12, 0, 0, 0, time.UTC)
	// Unique slugs keep the test independent of rows left by other runs.
	suffix := strconv.FormatInt(time.Now().UnixNano(), 10)

	sportMain := publishedNews("main-event-sport-"+suffix, base)
	sportMain.Category = models.CategoryInsides
	sportMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, sportMain))

	newsMain := publishedNews("main-event-news-"+suffix, base.Add(time.Minute))
	newsMain.Category = models.CategoryRegional
	newsMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, newsMain))

	// Step 1: mains in different categories must coexist, so a main event in
	// one category must not clear the main event of another category.
	gotSport, err := repo.GetBySlug(ctx, sportMain.Slug)
	require.NoError(t, err)
	assert.True(t, gotSport.MainEvent,
		"a main event in category %q must survive a main event in another category", models.CategoryInsides)

	gotNews, err := repo.GetByID(ctx, newsMain.ID)
	require.NoError(t, err)
	assert.True(t, gotNews.MainEvent,
		"a main event in category %q must survive a main event in another category", models.CategoryRegional)

	// Step 2: a second main event in the same category replaces the previous
	// one, and only within that category.
	secondSportMain := publishedNews("main-event-sport-second-"+suffix, base.Add(2*time.Minute))
	secondSportMain.Category = models.CategoryInsides
	secondSportMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, secondSportMain))

	gotSport, err = repo.GetByID(ctx, sportMain.ID)
	require.NoError(t, err)
	assert.False(t, gotSport.MainEvent,
		"the previous main event of category %q must be cleared", models.CategoryInsides)

	gotSecondSport, err := repo.GetByID(ctx, secondSportMain.ID)
	require.NoError(t, err)
	assert.True(t, gotSecondSport.MainEvent,
		"the new main event of category %q must be set", models.CategoryInsides)

	gotNews, err = repo.GetBySlug(ctx, newsMain.Slug)
	require.NoError(t, err)
	assert.True(t, gotNews.MainEvent,
		"the main event of category %q must not be touched by a rotation in another category", models.CategoryRegional)
}

func TestNewsRepo_ListPublished_CategoryFilterPaginatesMatchingRows(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.October, 1, 12, 0, 0, 0, time.UTC)

	sportSlugs := []string{"sport-1", "sport-2", "sport-3"}
	for i, slug := range sportSlugs {
		news := publishedNews(slug, base.Add(time.Duration(i)*time.Hour))
		news.Category = models.CategoryInsides
		require.NoError(t, repo.Create(ctx, news))
	}
	for i := 1; i <= 5; i++ {
		unrelated := publishedNews(fmt.Sprintf("unrelated-%02d", i), base.Add(time.Duration(i+10)*time.Hour))
		unrelated.Category = models.CategoryAnalytics
		require.NoError(t, repo.Create(ctx, unrelated))
	}

	sportCategory := models.CategoryInsides

	firstPage, err := repo.ListPublished(ctx, models.ListFilter{Category: &sportCategory, Limit: 2})
	require.NoError(t, err)
	require.Len(t, firstPage, 2)
	assert.Equal(t, "sport-3", firstPage[0].Slug)
	assert.Equal(t, "sport-2", firstPage[1].Slug)

	secondPage, err := repo.ListPublished(ctx, models.ListFilter{Category: &sportCategory, Limit: 2, Offset: 2})
	require.NoError(t, err)
	require.Len(t, secondPage, 1)
	assert.Equal(t, "sport-1", secondPage[0].Slug)

	emptyPage, err := repo.ListPublished(ctx, models.ListFilter{Category: &sportCategory, Limit: 2, Offset: 4})
	require.NoError(t, err)
	assert.Empty(t, emptyPage)
}

// TestMainEventRotationOnCategoryChange pins the rotation rule of a saved
// article: the destination category slot is cleared, the source category is
// left vacant, and unrelated categories keep their own main event.
func TestMainEventRotationOnCategoryChange(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 2, 12, 0, 0, 0, time.UTC)

	sportMain := publishedNews("rotation-sport-main", base)
	sportMain.Category = models.CategoryInsides
	sportMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, sportMain))

	// A main event of the destination category, set up before the move.
	newsMain := publishedNews("rotation-news-main", base.Add(time.Minute))
	newsMain.Category = models.CategoryRegional
	newsMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, newsMain))

	// Precondition: a main event in one category must not clear the main event
	// of another category.
	gotSportMain, err := repo.GetByID(ctx, sportMain.ID)
	require.NoError(t, err)
	require.True(t, gotSportMain.MainEvent,
		"the main event of %q must survive a main event in %q",
		models.CategoryInsides, models.CategoryRegional)

	gotNewsMain, err := repo.GetByID(ctx, newsMain.ID)
	require.NoError(t, err)
	require.True(t, gotNewsMain.MainEvent,
		"the main event of %q must be set", models.CategoryRegional)

	// Move the Sport main event into Регіональні новини in a single save, keeping the flag.
	sportMain.Category = models.CategoryRegional
	sportMain.MainEvent = true
	sportMain.UpdatedAt = base.Add(2 * time.Hour)
	require.NoError(t, repo.Update(ctx, sportMain))

	assert.Empty(t, publishedMainEventIDsInCategory(t, repo, models.CategoryInsides),
		"the source category %q must be left without a published main event", models.CategoryInsides)
	assert.Equal(t, []uuid.UUID{sportMain.ID},
		publishedMainEventIDsInCategory(t, repo, models.CategoryRegional),
		"the moved article must be the only main event of %q", models.CategoryRegional)

	gotPreviousNewsMain, err := repo.GetByID(ctx, newsMain.ID)
	require.NoError(t, err)
	assert.False(t, gotPreviousNewsMain.MainEvent,
		"the previous main event of the destination category %q must be cleared", models.CategoryRegional)

	gotMoved, err := repo.GetByID(ctx, sportMain.ID)
	require.NoError(t, err)
	assert.Equal(t, models.CategoryRegional, gotMoved.Category)
	assert.True(t, gotMoved.MainEvent, "the moved article must stay the main event")
}

// TestMainEventDraftUpdateClearsNothing pins that a draft never triggers the
// published rotation: publishing is the moment when slots are exchanged.
func TestMainEventDraftUpdateClearsNothing(t *testing.T) {
	pool := setupPool(t)
	repo := newsrepo.NewNewsRepo(pool)
	ctx := context.Background()
	base := time.Date(2026, time.November, 2, 12, 0, 0, 0, time.UTC)

	// Seeded with raw SQL: the repository cannot place mains in two categories
	// at once while rotation is still global, and this test covers only drafts.
	sportMain := publishedNews("draft-update-sport-main", base)
	sportMain.Category = models.CategoryInsides
	sportMain.MainEvent = true
	require.NoError(t, insertPublishedMainEventRaw(ctx, pool, sportMain))

	newsMain := publishedNews("draft-update-news-main", base.Add(time.Minute))
	newsMain.Category = models.CategoryRegional
	newsMain.MainEvent = true
	require.NoError(t, insertPublishedMainEventRaw(ctx, pool, newsMain))

	draft := newsFixture("draft-update-sport-draft", models.StatusDraft, base.Add(2*time.Minute))
	draft.Category = models.CategoryInsides
	require.NoError(t, repo.Create(ctx, draft))

	draft.MainEvent = true
	require.NoError(t, repo.Update(ctx, draft))

	gotSportMain, err := repo.GetByID(ctx, sportMain.ID)
	require.NoError(t, err)
	assert.True(t, gotSportMain.MainEvent,
		"a draft update must not clear the published main event of %q", models.CategoryInsides)

	gotNewsMain, err := repo.GetByID(ctx, newsMain.ID)
	require.NoError(t, err)
	assert.True(t, gotNewsMain.MainEvent,
		"a draft update must not clear the published main event of %q", models.CategoryRegional)

	gotDraft, err := repo.GetByID(ctx, draft.ID)
	require.NoError(t, err)
	assert.True(t, gotDraft.MainEvent, "a draft keeps its main_event flag until published")

	assert.Equal(t, []uuid.UUID{sportMain.ID},
		publishedMainEventIDsInCategory(t, repo, models.CategoryInsides))
	assert.Equal(t, []uuid.UUID{newsMain.ID},
		publishedMainEventIDsInCategory(t, repo, models.CategoryRegional))
}

// TestMainEventIndexBackstop checks the database-level invariant behind the
// repository rotation, bypassing the repository with raw SQL.
func TestMainEventIndexBackstop(t *testing.T) {
	base := time.Date(2026, time.November, 2, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name           string
		secondCategory models.Category
		wantConflict   bool
	}{
		{
			name:           "second published main event in the same category",
			secondCategory: models.CategoryInsides,
			wantConflict:   true,
		},
		{
			name:           "second published main event in another category",
			secondCategory: models.CategoryRegional,
			wantConflict:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool := setupPool(t)
			repo := newsrepo.NewNewsRepo(pool)
			ctx := context.Background()

			first := publishedNews("index-backstop-first", base)
			first.Category = models.CategoryInsides
			first.MainEvent = true
			require.NoError(t, repo.Create(ctx, first))

			second := publishedNews("index-backstop-second", base.Add(time.Minute))
			second.Category = tt.secondCategory
			second.MainEvent = true
			err := insertPublishedMainEventRaw(ctx, pool, second)

			if !tt.wantConflict {
				require.NoError(t, err,
					"the per-category index must allow a main event in another category")
				assert.Equal(t, []uuid.UUID{second.ID},
					publishedMainEventIDsInCategory(t, repo, tt.secondCategory))

				return
			}

			require.Error(t, err,
				"the index must reject a second published main event in the same category")

			var pgErr *pgconn.PgError
			require.True(t, errors.As(err, &pgErr), "expected a PostgreSQL error, got %v", err)
			assert.Equal(t, pgUniqueViolationCode, pgErr.Code)
			assert.Equal(t, indexNewsSinglePublishedMainEventPerCategory, pgErr.ConstraintName)

			_, err = repo.GetBySlug(ctx, second.Slug)
			assert.True(t, errors.Is(err, errs.ErrNewsNotFound),
				"the rejected insert must not leave a row behind, got %v", err)
			assert.Equal(t, []uuid.UUID{first.ID},
				publishedMainEventIDsInCategory(t, repo, models.CategoryInsides))
		})
	}
}

func TestNewsRepo_Video_CreateGetBySlug_RoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		slug  string
		video *models.Video
	}{
		{
			name: "file",
			slug: "video-file-round-trip",
			video: &models.Video{
				Kind: models.VideoKindFile,
				URL:  "https://example.com/videos/article.mp4",
			},
		},
		{
			name: "embed",
			slug: "video-embed-round-trip",
			video: &models.Video{
				Kind: models.VideoKindEmbed,
				URL:  "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ",
			},
		},
		{
			name:  "nil",
			slug:  "video-nil-round-trip",
			video: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := setupRepo(t)
			ctx := context.Background()

			news := draftNews(tt.slug)
			news.Media.Video = tt.video
			require.NoError(t, repo.Create(ctx, news))

			got, err := repo.GetBySlug(ctx, tt.slug)
			require.NoError(t, err)
			if tt.video == nil {
				assert.Nil(t, got.Media.Video, "nil Video must stay nil after Create/GetBySlug")
				return
			}

			require.NotNil(t, got.Media.Video, "Video must survive Create/GetBySlug")
			assert.Equal(t, tt.video.Kind, got.Media.Video.Kind)
			assert.Equal(t, tt.video.URL, got.Media.Video.URL)
		})
	}
}

func TestNewsRepo_Video_Update_SetsReplacesClears(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	news := draftNews("video-update-flow")
	require.NoError(t, repo.Create(ctx, news))

	got, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Nil(t, got.Media.Video, "fresh article must have no video")

	news.Media.Video = &models.Video{
		Kind: models.VideoKindFile,
		URL:  "https://example.com/videos/article.mp4",
	}
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	require.NotNil(t, got.Media.Video, "update must persist setting a file video")
	assert.Equal(t, models.VideoKindFile, got.Media.Video.Kind)
	assert.Equal(t, "https://example.com/videos/article.mp4", got.Media.Video.URL)

	news.Media.Video = &models.Video{
		Kind: models.VideoKindEmbed,
		URL:  "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ",
	}
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	require.NotNil(t, got.Media.Video, "update must persist replacing the video with an embed")
	assert.Equal(t, models.VideoKindEmbed, got.Media.Video.Kind)
	assert.Equal(t, "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ", got.Media.Video.URL)

	news.Media.Video = nil
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Nil(t, got.Media.Video, "update must persist clearing the video")
}

func TestNewsRepo_Video_ListAndListPublishedCarryVideo(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	fileNews := publishedNews("video-list-file", base)
	fileNews.Media.Video = &models.Video{
		Kind: models.VideoKindFile,
		URL:  "https://example.com/videos/list-file.mp4",
	}
	embedNews := publishedNews("video-list-embed", base.Add(time.Hour))
	embedNews.Media.Video = &models.Video{
		Kind: models.VideoKindEmbed,
		URL:  "https://player.vimeo.com/video/123456789",
	}
	plain := newsFixture("video-list-plain", models.StatusDraft, base.Add(2*time.Hour))

	require.NoError(t, repo.Create(ctx, fileNews))
	require.NoError(t, repo.Create(ctx, embedNews))
	require.NoError(t, repo.Create(ctx, plain))

	bySlug := func(items []*models.News) map[string]*models.News {
		mapped := make(map[string]*models.News, len(items))
		for _, item := range items {
			mapped[item.Slug] = item
		}
		return mapped
	}

	items, err := repo.List(ctx, models.ListFilter{Limit: 20})
	require.NoError(t, err)
	listed := bySlug(items)
	require.Contains(t, listed, fileNews.Slug)
	require.Contains(t, listed, embedNews.Slug)
	require.Contains(t, listed, plain.Slug)
	require.NotNil(t, listed[fileNews.Slug].Media.Video, "List must carry the file video")
	assert.Equal(t, models.VideoKindFile, listed[fileNews.Slug].Media.Video.Kind)
	assert.Equal(t, "https://example.com/videos/list-file.mp4", listed[fileNews.Slug].Media.Video.URL)
	require.NotNil(t, listed[embedNews.Slug].Media.Video, "List must carry the embed video")
	assert.Equal(t, models.VideoKindEmbed, listed[embedNews.Slug].Media.Video.Kind)
	assert.Equal(t, "https://player.vimeo.com/video/123456789", listed[embedNews.Slug].Media.Video.URL)
	assert.Nil(t, listed[plain.Slug].Media.Video, "List must keep nil video nil")

	published, err := repo.ListPublished(ctx, models.ListFilter{Limit: 20})
	require.NoError(t, err)
	require.Len(t, published, 2, "drafts must not appear in the public list")
	publishedBySlug := bySlug(published)
	require.Contains(t, publishedBySlug, fileNews.Slug)
	require.Contains(t, publishedBySlug, embedNews.Slug)
	require.NotNil(t, publishedBySlug[fileNews.Slug].Media.Video, "ListPublished must carry the file video")
	assert.Equal(t, models.VideoKindFile, publishedBySlug[fileNews.Slug].Media.Video.Kind)
	assert.Equal(t, "https://example.com/videos/list-file.mp4", publishedBySlug[fileNews.Slug].Media.Video.URL)
	require.NotNil(t, publishedBySlug[embedNews.Slug].Media.Video, "ListPublished must carry the embed video")
	assert.Equal(t, models.VideoKindEmbed, publishedBySlug[embedNews.Slug].Media.Video.Kind)
	assert.Equal(t, "https://player.vimeo.com/video/123456789", publishedBySlug[embedNews.Slug].Media.Video.URL)
}

func TestNewsRepo_Video_CheckConstraintRejectsKindWithoutURL(t *testing.T) {
	const constraint = "news_video_consistent"

	t.Run("insert", func(t *testing.T) {
		pool := setupPool(t)
		ctx := context.Background()

		_, err := pool.Exec(ctx, `INSERT INTO news
			(id, slug, category, title, status, video_kind, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, 'file', now(), now())`,
			uuid.New(), "video-check-insert", models.CategoryRegional, "Video check", models.StatusDraft,
		)
		require.Error(t, err, "video_kind without video_url must violate the consistency check")

		var pgErr *pgconn.PgError
		require.True(t, errors.As(err, &pgErr), "expected a PostgreSQL error, got %v", err)
		assert.Equal(t, pgCheckViolationCode, pgErr.Code)
		assert.Equal(t, constraint, pgErr.ConstraintName)

		_, err = newsrepo.NewNewsRepo(pool).GetBySlug(ctx, "video-check-insert")
		assert.True(t, errors.Is(err, errs.ErrNewsNotFound),
			"the rejected insert must not leave a row behind, got %v", err)
	})

	t.Run("update", func(t *testing.T) {
		pool := setupPool(t)
		ctx := context.Background()
		repo := newsrepo.NewNewsRepo(pool)

		news := draftNews("video-check-update")
		require.NoError(t, repo.Create(ctx, news))

		_, err := pool.Exec(ctx, `UPDATE news SET video_kind = 'file' WHERE id = $1`, news.ID)
		require.Error(t, err, "setting video_kind without video_url must violate the consistency check")

		var pgErr *pgconn.PgError
		require.True(t, errors.As(err, &pgErr), "expected a PostgreSQL error, got %v", err)
		assert.Equal(t, pgCheckViolationCode, pgErr.Code)
		assert.Equal(t, constraint, pgErr.ConstraintName)

		got, err := repo.GetBySlug(ctx, news.Slug)
		require.NoError(t, err)
		assert.Nil(t, got.Media.Video, "the rejected update must not change the video")
	})
}

func TestNewsRepo_ImageURLs_CreateGetBySlug_RoundTrip(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	want := []string{
		"https://example.com/images/01.jpg",
		"https://example.com/images/02.jpg",
		"https://example.com/images/03.jpg",
	}
	news := draftNews("images-round-trip")
	news.Media.Images = testsupport.Photos(want, nil, nil)
	require.NoError(t, repo.Create(ctx, news))

	bySlug, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, want, testsupport.PhotoURLs(bySlug.Media.Images), "Create/GetBySlug must round-trip image URLs in order")

	byID, err := repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.Equal(t, want, testsupport.PhotoURLs(byID.Media.Images), "Create/GetByID must round-trip image URLs in order")
}

func TestNewsRepo_ImageURLs_EmptyReadsBackEmpty(t *testing.T) {
	tests := []struct {
		name   string
		slug   string
		images []string
	}{
		{"nil", "images-empty-nil", nil},
		{"empty", "images-empty-slice", []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := setupRepo(t)
			ctx := context.Background()

			news := draftNews(tt.slug)
			news.Media.Images = testsupport.Photos(tt.images, nil, nil)
			require.NoError(t, repo.Create(ctx, news))

			got, err := repo.GetBySlug(ctx, tt.slug)
			require.NoError(t, err)
			assert.Empty(t, testsupport.PhotoURLs(got.Media.Images), "no images must read back as empty")
			assert.Len(t, testsupport.PhotoURLs(got.Media.Images), 0, "no images must read back as a len-0 slice")
		})
	}
}

func TestNewsRepo_ImageURLs_Update_ReplacesList(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	first := "https://example.com/images/01.jpg"
	second := "https://example.com/images/02.jpg"
	third := "https://example.com/images/03.jpg"

	news := draftNews("images-update-flow")
	news.Media.Images = testsupport.Photos([]string{first, second, third}, nil, nil)
	require.NoError(t, repo.Create(ctx, news))

	news.Media.Images = testsupport.Photos([]string{third, first, second}, nil, nil)
	require.NoError(t, repo.Update(ctx, news))
	got, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, []string{third, first, second}, testsupport.PhotoURLs(got.Media.Images),
		"update must persist the reordered image list")

	news.Media.Images = testsupport.Photos([]string{second}, nil, nil)
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, []string{second}, testsupport.PhotoURLs(got.Media.Images),
		"update must persist shrinking the image list to one")

	news.Media.Images = testsupport.Photos(nil, nil, nil)
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Empty(t, testsupport.PhotoURLs(got.Media.Images), "update must persist clearing the image list")
	assert.Len(t, testsupport.PhotoURLs(got.Media.Images), 0)
}

func TestNewsRepo_ImageURLs_ListAndListPublishedCarryImageURLs(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	withImages := publishedNews("images-list-with", base)
	withImages.Media.Images = testsupport.Photos([]string{
		"https://example.com/images/01.jpg",
		"https://example.com/images/02.jpg",
	}, nil, nil)
	otherImages := publishedNews("images-list-other", base.Add(time.Hour))
	otherImages.Media.Images = testsupport.Photos([]string{"https://example.com/images/09.jpg"}, nil, nil)
	plain := newsFixture("images-list-plain", models.StatusDraft, base.Add(2*time.Hour))

	require.NoError(t, repo.Create(ctx, withImages))
	require.NoError(t, repo.Create(ctx, otherImages))
	require.NoError(t, repo.Create(ctx, plain))

	bySlug := func(items []*models.News) map[string]*models.News {
		mapped := make(map[string]*models.News, len(items))
		for _, item := range items {
			mapped[item.Slug] = item
		}
		return mapped
	}

	items, err := repo.List(ctx, models.ListFilter{Limit: 20})
	require.NoError(t, err)
	listed := bySlug(items)
	require.Contains(t, listed, withImages.Slug)
	require.Contains(t, listed, otherImages.Slug)
	require.Contains(t, listed, plain.Slug)
	assert.Equal(t, testsupport.PhotoURLs(withImages.Media.Images), testsupport.PhotoURLs(listed[withImages.Slug].Media.Images),
		"List must carry image URLs in order")
	assert.Equal(t, testsupport.PhotoURLs(otherImages.Media.Images), testsupport.PhotoURLs(listed[otherImages.Slug].Media.Images),
		"List must carry image URLs in order")
	assert.Empty(t, testsupport.PhotoURLs(listed[plain.Slug].Media.Images), "List must keep missing images empty")

	published, err := repo.ListPublished(ctx, models.ListFilter{Limit: 20})
	require.NoError(t, err)
	require.Len(t, published, 2, "drafts must not appear in the public list")
	publishedBySlug := bySlug(published)
	require.Contains(t, publishedBySlug, withImages.Slug)
	require.Contains(t, publishedBySlug, otherImages.Slug)
	assert.Equal(t, testsupport.PhotoURLs(withImages.Media.Images), testsupport.PhotoURLs(publishedBySlug[withImages.Slug].Media.Images),
		"ListPublished must carry image URLs in order")
	assert.Equal(t, testsupport.PhotoURLs(otherImages.Media.Images), testsupport.PhotoURLs(publishedBySlug[otherImages.Slug].Media.Images),
		"ListPublished must carry image URLs in order")
}

func TestNewsRepo_ImageURLs_CreateElevenRejectsMaxCheck(t *testing.T) {
	const constraint = "news_image_urls_max"

	repo := setupRepo(t)
	ctx := context.Background()

	news := draftNews("images-eleven-rejected")
	for i := 1; i <= 11; i++ {
		news.Media.Images = append(news.Media.Images,
			models.Photo{URL: fmt.Sprintf("https://example.com/images/%02d.jpg", i)})
	}

	err := repo.Create(ctx, news)
	require.Error(t, err, "the max-10 check must reject 11 image URLs")

	var pgErr *pgconn.PgError
	require.True(t, errors.As(err, &pgErr), "expected a PostgreSQL error, got %v", err)
	assert.Equal(t, pgCheckViolationCode, pgErr.Code)
	assert.Equal(t, constraint, pgErr.ConstraintName,
		"11 images must be rejected by news_image_urls_max")

	_, err = repo.GetBySlug(ctx, news.Slug)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound),
		"the rejected insert must not leave a row behind, got %v", err)
}

func TestNewsRepo_ImageURLs_VideoAndImagesCoexist(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	images := []string{
		"https://example.com/images/01.jpg",
		"https://example.com/images/02.jpg",
	}
	news := draftNews("images-video-coexist")
	news.Media.Video = &models.Video{
		Kind: models.VideoKindFile,
		URL:  "https://example.com/videos/article.mp4",
	}
	news.Media.Images = testsupport.Photos(images, nil, nil)
	require.NoError(t, repo.Create(ctx, news))

	got, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	require.NotNil(t, got.Media.Video, "video must survive alongside images")
	assert.Equal(t, models.VideoKindFile, got.Media.Video.Kind)
	assert.Equal(t, "https://example.com/videos/article.mp4", got.Media.Video.URL)
	assert.Equal(t, images, testsupport.PhotoURLs(got.Media.Images), "images must survive alongside video")

	news.Media.Images = testsupport.Photos([]string{images[1]}, nil, nil)
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	require.NotNil(t, got.Media.Video, "updating images must keep the video")
	assert.Equal(t, models.VideoKindFile, got.Media.Video.Kind)
	assert.Equal(t, "https://example.com/videos/article.mp4", got.Media.Video.URL)
	assert.Equal(t, []string{images[1]}, testsupport.PhotoURLs(got.Media.Images))

	news.Media.Video = nil
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Nil(t, got.Media.Video, "clearing the video must be possible with images present")
	assert.Equal(t, []string{images[1]}, testsupport.PhotoURLs(got.Media.Images),
		"clearing the video must keep the images")
}

// --- Hero: site-wide home-page flag ---
// The published hero is a single global slot; a draft hero never displaces it.
// ListPublished ignores the hero flag; the home feed and GetHero resolve it.

func publishedHeroIDs(t *testing.T, repo *newsrepo.NewsRepo) []uuid.UUID {
	t.Helper()

	items, err := repo.ListPublished(context.Background(), models.ListFilter{Limit: 100})
	require.NoError(t, err)

	var ids []uuid.UUID
	for _, item := range items {
		if item.Hero {
			ids = append(ids, item.ID)
		}
	}

	return ids
}

func requireSinglePublishedHero(t *testing.T, repo *newsrepo.NewsRepo, wantID uuid.UUID) {
	t.Helper()

	ids := publishedHeroIDs(t, repo)
	require.Len(t, ids, 1, "exactly one published article may remain the hero")
	assert.Equal(t, wantID, ids[0])
}

func TestNewsRepo_HeroRoundTrip(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	news := draftNews("hero-round-trip")
	news.Hero = true
	require.NoError(t, repo.Create(ctx, news))

	got, err := repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.True(t, got.Hero, "create must persist hero")

	bySlug, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.True(t, bySlug.Hero, "GetBySlug must return the stored hero flag")

	news.Hero = false
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.False(t, got.Hero, "update must persist clearing hero")

	news.Hero = true
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.True(t, got.Hero, "update must persist setting hero")
}

func TestNewsRepo_Create_PublishedHeroReplacesPrevious(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	previous := publishedNews("previous-hero", base)
	previous.Hero = true
	require.NoError(t, repo.Create(ctx, previous))

	replacement := publishedNews("replacement-hero", base.Add(time.Hour))
	replacement.Hero = true
	require.NoError(t, repo.Create(ctx, replacement))

	requireSinglePublishedHero(t, repo, replacement.ID)

	gotPrevious, err := repo.GetByID(ctx, previous.ID)
	require.NoError(t, err)
	assert.False(t, gotPrevious.Hero, "the previous published hero must be cleared")
}

func TestNewsRepo_Update_PublishedHeroReplacesPrevious(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	previous := publishedNews("previous-hero-update", base)
	previous.Hero = true
	require.NoError(t, repo.Create(ctx, previous))

	target := publishedNews("replacement-hero-update", base.Add(time.Hour))
	require.NoError(t, repo.Create(ctx, target))
	requireSinglePublishedHero(t, repo, previous.ID)

	target.Hero = true
	target.UpdatedAt = base.Add(2 * time.Hour)
	require.NoError(t, repo.Update(ctx, target))

	requireSinglePublishedHero(t, repo, target.ID)
}

func TestNewsRepo_DraftHeroKeepsPublishedHero(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	published := publishedNews("published-hero", base)
	published.Hero = true
	require.NoError(t, repo.Create(ctx, published))

	draft := newsFixture("draft-hero", models.StatusDraft, base.Add(time.Hour))
	draft.Hero = true
	require.NoError(t, repo.Create(ctx, draft))

	requireSinglePublishedHero(t, repo, published.ID)

	gotDraft, err := repo.GetByID(ctx, draft.ID)
	require.NoError(t, err)
	assert.True(t, gotDraft.Hero, "a draft keeps its hero flag until published")
}

// --- Home feed and hero pick: the newest-main rule ---
// The hero pick (the assigned hero, else the newest published main event of any
// category) is excluded from the feed. The lead is the newest main event other
// than the hero pick. The rest is newest first; other main events get no special
// place. Limit/Offset apply after ordering. GetHero resolves the pick.

func homeSlugs(items []*models.News) []string {
	slugs := make([]string, 0, len(items))
	for _, item := range items {
		slugs = append(slugs, item.Slug)
	}

	return slugs
}

func TestNewsRepo_ListHomeFeed_WithAssignedHero(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	hero := publishedNews("home-hero", base)
	hero.Category = models.CategoryAnalytics
	hero.Hero = true
	require.NoError(t, repo.Create(ctx, hero))

	newsMain := publishedNews("home-regional-main", base.Add(time.Hour))
	newsMain.Category = models.CategoryRegional
	newsMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, newsMain))

	olderRegular := publishedNews("home-older-regular", base.Add(2*time.Hour))
	olderRegular.Category = models.CategoryRegional
	require.NoError(t, repo.Create(ctx, olderRegular))

	sportMain := publishedNews("home-sport-main", base.Add(3*time.Hour))
	sportMain.Category = models.CategoryInsides
	sportMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, sportMain))

	newestRegular := publishedNews("home-newest-regular", base.Add(4*time.Hour))
	newestRegular.Category = models.CategoryRegional
	require.NoError(t, repo.Create(ctx, newestRegular))

	draft := newsFixture("home-draft", models.StatusDraft, base.Add(5*time.Hour))
	require.NoError(t, repo.Create(ctx, draft))

	items, err := repo.ListHomeFeed(ctx, models.ListFilter{Limit: 20})
	require.NoError(t, err)
	assert.Equal(t, []string{
		"home-sport-main",
		"home-newest-regular",
		"home-older-regular",
		"home-regional-main",
	}, homeSlugs(items), "the hero must be excluded, the newest main must lead, the other main is a regular card by date")
	for _, item := range items {
		assert.NotEqual(t, "home-hero", item.Slug, "the assigned hero must never appear in its own feed")
		assert.NotEqual(t, "home-draft", item.Slug, "drafts must not appear in the home feed")
	}
}

func TestNewsRepo_ListHomeFeed_PaginatesAfterOrdering(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	hero := publishedNews("home-page-hero", base)
	hero.Category = models.CategoryRegional
	hero.Hero = true
	require.NoError(t, repo.Create(ctx, hero))

	regularOld := publishedNews("home-page-01", base.Add(time.Hour))
	regularOld.Category = models.CategoryRegional
	require.NoError(t, repo.Create(ctx, regularOld))

	newsMain := publishedNews("home-page-02", base.Add(2*time.Hour))
	newsMain.Category = models.CategoryRegional
	newsMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, newsMain))

	sportMain := publishedNews("home-page-03", base.Add(3*time.Hour))
	sportMain.Category = models.CategoryInsides
	sportMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, sportMain))

	regularNew := publishedNews("home-page-04", base.Add(4*time.Hour))
	regularNew.Category = models.CategoryRegional
	require.NoError(t, repo.Create(ctx, regularNew))

	// Lead first (newest main), then the rest newest first; the older main
	// is an ordinary card ordered by date.
	wantOrder := []string{"home-page-03", "home-page-04", "home-page-02", "home-page-01"}

	first, err := repo.ListHomeFeed(ctx, models.ListFilter{Limit: 2})
	require.NoError(t, err)
	require.Len(t, first, 2)
	assert.Equal(t, wantOrder[:2], homeSlugs(first))

	second, err := repo.ListHomeFeed(ctx, models.ListFilter{Limit: 2, Offset: 2})
	require.NoError(t, err)
	require.Len(t, second, 2, "offset must apply after the hero exclusion and lead promotion")
	assert.Equal(t, wantOrder[2:], homeSlugs(second))

	seen := map[string]bool{}
	for _, item := range append(first, second...) {
		assert.False(t, seen[item.Slug], "pages must not repeat %q", item.Slug)
		seen[item.Slug] = true
		assert.NotEqual(t, "home-page-hero", item.Slug)
	}

	empty, err := repo.ListHomeFeed(ctx, models.ListFilter{Limit: 2, Offset: 4})
	require.NoError(t, err)
	assert.Empty(t, empty)
}

func TestNewsRepo_ListHomeFeed_WithoutHeroNewestMainExcludedSecondLeads(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	newsMain := publishedNews("home-fallback-regional-main", base.Add(2*time.Hour))
	newsMain.Category = models.CategoryRegional
	newsMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, newsMain))

	sportMain := publishedNews("home-fallback-sport-main", base.Add(3*time.Hour))
	sportMain.Category = models.CategoryInsides
	sportMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, sportMain))

	regular := publishedNews("home-fallback-regular", base.Add(4*time.Hour))
	regular.Category = models.CategoryRegional
	require.NoError(t, repo.Create(ctx, regular))

	items, err := repo.ListHomeFeed(ctx, models.ListFilter{Limit: 20})
	require.NoError(t, err)
	assert.Equal(t, []string{
		"home-fallback-regional-main",
		"home-fallback-regular",
	}, homeSlugs(items), "without an assigned hero the newest main is the hero pick and is excluded: the second-newest main leads")
}

func TestNewsRepo_GetHero_PrefersAssignedOverNewestMain(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	hero := publishedNews("hero-pick-assigned", base)
	hero.Category = models.CategoryAnalytics
	hero.Hero = true
	require.NoError(t, repo.Create(ctx, hero))

	newsMain := publishedNews("hero-pick-regional-main", base.Add(time.Hour))
	newsMain.Category = models.CategoryRegional
	newsMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, newsMain))

	sportMain := publishedNews("hero-pick-sport-main", base.Add(2*time.Hour))
	sportMain.Category = models.CategoryInsides
	sportMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, sportMain))

	got, err := repo.GetHero(ctx, models.LangUA)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "hero-pick-assigned", got.Slug, "the assigned hero must win over any main event")
}

func TestNewsRepo_GetHero_FallsBackToNewestMain(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	newsMain := publishedNews("hero-fallback-regional-main", base)
	newsMain.Category = models.CategoryRegional
	newsMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, newsMain))

	sportMain := publishedNews("hero-fallback-sport-main", base.Add(time.Hour))
	sportMain.Category = models.CategoryInsides
	sportMain.MainEvent = true
	require.NoError(t, repo.Create(ctx, sportMain))

	plain := publishedNews("hero-fallback-plain", base.Add(2*time.Hour))
	plain.Category = models.CategoryRegional
	require.NoError(t, repo.Create(ctx, plain))

	got, err := repo.GetHero(ctx, models.LangUA)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "hero-fallback-sport-main", got.Slug, "without an assigned hero the newest main of any category is the hero")
}

func TestNewsRepo_GetHero_NotFoundWhenNone(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	plain := publishedNews("hero-none-plain", base)
	plain.Category = models.CategoryRegional
	require.NoError(t, repo.Create(ctx, plain))

	plainNewer := publishedNews("hero-none-plain-newer", base.Add(time.Hour))
	plainNewer.Category = models.CategoryInsides
	require.NoError(t, repo.Create(ctx, plainNewer))

	draftHero := newsFixture("hero-none-draft", models.StatusDraft, base.Add(2*time.Hour))
	draftHero.Hero = true
	require.NoError(t, repo.Create(ctx, draftHero))

	_, err := repo.GetHero(ctx, models.LangUA)
	assert.True(t, errors.Is(err, errs.ErrNewsNotFound), "with no hero and no mains the hero pick must be missing, expected ErrNewsNotFound, got %v", err)
}

// --- Slug history: a replaced slug keeps opening its article ---

// renameSlug stores news under a new slug through Update.
func renameSlug(t *testing.T, repo *newsrepo.NewsRepo, news *models.News, slug string) {
	t.Helper()

	news.Slug = slug
	news.UpdatedAt = time.Now().UTC()
	require.NoError(t, repo.Update(context.Background(), news))
}

func TestNewsRepo_SlugChange_OldSlugOpensArticle(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	news := publishedNews("staryi-slug", time.Now().UTC())
	require.NoError(t, repo.Create(ctx, news))

	renameSlug(t, repo, news, "novyi-slug")

	got, err := repo.GetLocalizedBySlug(ctx, "staryi-slug", models.LangUA)
	require.NoError(t, err)
	assert.Equal(t, news.ID, got.ID)
	assert.Equal(t, "novyi-slug", got.Slug, "the old link returns the current slug")

	got, err = repo.GetLocalizedBySlug(ctx, "novyi-slug", models.LangUA)
	require.NoError(t, err)
	assert.Equal(t, news.ID, got.ID)

	_, err = repo.GetBySlug(ctx, "staryi-slug")
	assert.ErrorIs(t, err, errs.ErrNewsNotFound, "the admin lookup works on current slugs only")
}

func TestNewsRepo_SlugChange_ChainKeepsEveryOldSlug(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	news := publishedNews("pershyi", time.Now().UTC())
	require.NoError(t, repo.Create(ctx, news))

	renameSlug(t, repo, news, "druhyi")
	renameSlug(t, repo, news, "tretii")

	for _, slug := range []string{"pershyi", "druhyi", "tretii"} {
		got, err := repo.GetLocalizedBySlug(ctx, slug, models.LangUA)
		require.NoError(t, err, slug)
		assert.Equal(t, "tretii", got.Slug, slug)
	}
}

func TestNewsRepo_SlugChange_ArticleTakesBackOwnOldSlug(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	news := draftNews("pershyi")
	require.NoError(t, repo.Create(ctx, news))

	renameSlug(t, repo, news, "druhyi")
	renameSlug(t, repo, news, "pershyi")

	got, err := repo.GetBySlug(ctx, "pershyi")
	require.NoError(t, err)
	assert.Equal(t, news.ID, got.ID)

	taken, err := repo.SlugTaken(ctx, "druhyi", news.ID)
	require.NoError(t, err)
	assert.False(t, taken, "an article's own old slug is free for it")
}

func TestNewsRepo_SlugTaken(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	owner := draftNews("staryi")
	require.NoError(t, repo.Create(ctx, owner))
	renameSlug(t, repo, owner, "potochnyi")
	other := draftNews("inshyi")
	require.NoError(t, repo.Create(ctx, other))

	tests := []struct {
		name      string
		slug      string
		excludeID uuid.UUID
		want      bool
	}{
		{name: "current slug of another article", slug: "potochnyi", excludeID: other.ID, want: true},
		{name: "old slug of another article", slug: "staryi", excludeID: other.ID, want: true},
		{name: "own current slug", slug: "potochnyi", excludeID: owner.ID},
		{name: "own old slug", slug: "staryi", excludeID: owner.ID},
		{name: "free slug", slug: "vilnyi", excludeID: other.ID},
		{name: "taken for a new article", slug: "staryi", excludeID: uuid.Nil, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			taken, err := repo.SlugTaken(ctx, tt.slug, tt.excludeID)

			require.NoError(t, err)
			assert.Equal(t, tt.want, taken)
		})
	}
}

func TestNewsRepo_SlugOfAnotherArticleHistoryIsConflict(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	owner := draftNews("staryi")
	require.NoError(t, repo.Create(ctx, owner))
	renameSlug(t, repo, owner, "potochnyi")

	err := repo.Create(ctx, draftNews("staryi"))
	assert.ErrorIs(t, err, errs.ErrConflict, "create must not take another article's old slug")

	other := draftNews("inshyi")
	require.NoError(t, repo.Create(ctx, other))
	other.Slug = "staryi"
	err = repo.Update(ctx, other)
	assert.ErrorIs(t, err, errs.ErrConflict, "update must not take another article's old slug")

	got, err := repo.GetBySlug(ctx, "inshyi")
	require.NoError(t, err, "a rejected rename leaves the article untouched")
	assert.Equal(t, other.ID, got.ID)
}

func TestNewsRepo_SlugHistoryGoesWithDeletedArticle(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	news := draftNews("staryi")
	require.NoError(t, repo.Create(ctx, news))
	renameSlug(t, repo, news, "novyi")

	require.NoError(t, repo.Delete(ctx, news.ID))

	taken, err := repo.SlugTaken(ctx, "staryi", uuid.Nil)
	require.NoError(t, err)
	assert.False(t, taken, "a deleted article frees its old slugs")
	require.NoError(t, repo.Create(ctx, draftNews("staryi")))
}

func TestViewRepo_RecordView_OldSlugCountsForArticle(t *testing.T) {
	pool := setupPool(t)
	repo := newsrepo.NewNewsRepo(pool)
	views := newsrepo.NewViewRepo(pool)
	ctx := context.Background()
	news := publishedNews("staryi", time.Now().UTC())
	require.NoError(t, repo.Create(ctx, news))
	renameSlug(t, repo, news, "novyi")

	count, err := views.RecordView(ctx, "staryi", uuid.New(), time.Hour)
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)

	count, err = views.RecordView(ctx, "novyi", uuid.New(), time.Hour)
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
}

// --- Search ---

// searchResultSlugs collects the slugs of search results in returned order.
func searchResultSlugs(items []*models.News) []string {
	slugs := make([]string, 0, len(items))
	for _, item := range items {
		slugs = append(slugs, item.Slug)
	}

	return slugs
}

// TestNewsRepo_SearchPublished pins the public live-search query: published
// titles only, newest publication first, wildcard characters matched
// literally, and LIMIT applied. It truncates the news table, so it runs only
// when DATABASE_URL points at a disposable test database.
func TestNewsRepo_SearchPublished(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 3, 12, 0, 0, 0, time.UTC)

	// Two published articles share the word "Пошуков"; the draft matches too.
	older := publishedNews("search-older", base)
	older.Title = "Пошукова стаття про бюджет"
	newer := publishedNews("search-newer", base.Add(time.Hour))
	newer.Title = "Пошуковий огляд бюджету"
	draft := newsFixture("search-draft", models.StatusDraft, base.Add(2*time.Hour))
	draft.Title = "Пошукова чернетка про бюджет"

	// Literal wildcard characters in the title.
	percent := publishedNews("search-percent", base.Add(3*time.Hour))
	percent.Title = "Зростання на 15% у листопаді"
	underscored := publishedNews("search-underscore", base.Add(4*time.Hour))
	underscored.Title = "Файл news_2026 у релізі"

	// A literal backslash must survive the LIKE escape character.
	backslash := publishedNews("search-backslash", base.Add(5*time.Hour))
	backslash.Title = "Шлях C:\\новини"

	// Three further published articles for the LIMIT check.
	limitOldest := publishedNews("search-limit-oldest", base.Add(10*time.Hour))
	limitOldest.Title = "Ліміт перший"
	limitMiddle := publishedNews("search-limit-middle", base.Add(11*time.Hour))
	limitMiddle.Title = "Ліміт другий"
	limitNewest := publishedNews("search-limit-newest", base.Add(12*time.Hour))
	limitNewest.Title = "Ліміт третій"

	// Inserted out of publication order on purpose: results must be ordered by
	// published_at, not by insertion or creation.
	for _, news := range []*models.News{
		limitMiddle, newer, percent, older, draft, limitNewest, underscored, backslash, limitOldest,
	} {
		require.NoError(t, repo.Create(ctx, news), "seed %s", news.Slug)
	}

	t.Run("published titles newest first, drafts excluded", func(t *testing.T) {
		items, err := repo.SearchPublished(ctx, "Пошуков", models.LangUA, 10)
		require.NoError(t, err)
		require.Len(t, items, 2, "only published articles may match; the matching draft must stay hidden")
		assert.Equal(t, []string{"search-newer", "search-older"}, searchResultSlugs(items),
			"newer publication must come first")
		for _, item := range items {
			assert.Equal(t, models.StatusPublished, item.Status)
		}
	})

	literalWildcardTests := []struct {
		name      string
		query     string
		wantSlugs []string
	}{
		{
			name:      "percent is matched literally, not as a wildcard",
			query:     "%",
			wantSlugs: []string{"search-percent"},
		},
		{
			name:      "underscore is matched literally, not as a wildcard",
			query:     "_",
			wantSlugs: []string{"search-underscore"},
		},
		{
			name:      "backslash is matched literally, not as the escape character",
			query:     "\\",
			wantSlugs: []string{"search-backslash"},
		},
		{
			name:      "common letter returns only titles containing it",
			query:     "б",
			wantSlugs: []string{"search-newer", "search-older"},
		},
	}

	for _, tt := range literalWildcardTests {
		t.Run(tt.name, func(t *testing.T) {
			items, err := repo.SearchPublished(ctx, tt.query, models.LangUA, 10)
			require.NoError(t, err)
			assert.Equal(t, tt.wantSlugs, searchResultSlugs(items),
				"query %q must match titles literally", tt.query)
			for _, item := range items {
				assert.True(t, strings.Contains(item.Title, tt.query),
					"result %q must genuinely contain %q in its title", item.Slug, tt.query)
			}
		})
	}

	t.Run("limit is respected", func(t *testing.T) {
		items, err := repo.SearchPublished(ctx, "Ліміт", models.LangUA, 2)
		require.NoError(t, err)
		require.Len(t, items, 2, "LIMIT 2 must cap three matching published articles")
		assert.Equal(t, []string{"search-limit-newest", "search-limit-middle"}, searchResultSlugs(items),
			"the surviving two must be the newest publications")
	})
}

// --- Scheduled publication ---

// Scheduled-publication queries against PostgreSQL. These tests only run when
// DATABASE_URL is set; setupRepo skips otherwise.

// scheduledDraft builds a draft with a planned publication time.
func scheduledDraft(slug string, planned time.Time) *models.News {
	news := newsFixture(slug, models.StatusDraft, planned.Add(-time.Hour))
	news.PublishAt = &planned

	return news
}

// scheduledSlugs collects article slugs in returned order.
func scheduledSlugs(items []*models.News) []string {
	slugs := make([]string, 0, len(items))
	for _, item := range items {
		slugs = append(slugs, item.Slug)
	}

	return slugs
}

// requirePublishAtEqual pins the stored planned time.
func requirePublishAtEqual(t *testing.T, news *models.News, want time.Time) {
	t.Helper()

	require.NotNil(t, news.PublishAt)
	assert.True(t, news.PublishAt.Equal(want),
		"publish_at %v, want %v", news.PublishAt, want)
}

func TestNewsRepo_ScheduleRoundTrip(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	planned := time.Date(2027, time.January, 15, 7, 0, 0, 0, time.UTC)

	news := scheduledDraft("schedule-round-trip", planned)
	require.NoError(t, repo.Create(ctx, news))

	got, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, models.StatusDraft, got.Status)
	requirePublishAtEqual(t, got, planned)
	assert.Nil(t, got.PublishedAt)

	news.Title = "Оновлений заголовок"
	require.NoError(t, repo.Update(ctx, news))

	got, err = repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.Equal(t, "Оновлений заголовок", got.Title)
	assert.Equal(t, models.StatusDraft, got.Status)
	requirePublishAtEqual(t, got, planned)
	assert.Nil(t, got.PublishedAt)
}

func TestNewsRepo_ListDueOnlyDraftsWithPastPublishAtEarliestFirst(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	now := time.Date(2026, time.December, 7, 12, 0, 0, 0, time.UTC)

	earliest := scheduledDraft("due-earliest", now.Add(-2*time.Hour))
	later := scheduledDraft("due-later", now.Add(-time.Hour))
	future := scheduledDraft("due-future", now.Add(time.Hour))
	plain := draftNews("due-plain")
	published := publishedNews("due-published", now.Add(-3*time.Hour))

	// Inserted out of time order: ordering must come from publish_at.
	for _, news := range []*models.News{later, plain, published, earliest, future} {
		require.NoError(t, repo.Create(ctx, news), "seed %s", news.Slug)
	}

	due, err := repo.ListDue(ctx, now)
	require.NoError(t, err)
	assert.Equal(t, []string{"due-earliest", "due-later"}, scheduledSlugs(due),
		"only due drafts may be listed, earliest planned time first")

	none, err := repo.ListDue(ctx, now.Add(-3*time.Hour))
	require.NoError(t, err)
	assert.Empty(t, none, "nothing is due before its planned time")
}

func TestNewsRepo_PublishScheduledUsesPlannedTimeAndClearsSchedule(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	planned := time.Date(2026, time.December, 7, 7, 0, 0, 0, time.UTC)
	now := planned.Add(2 * time.Hour)

	news := scheduledDraft("publish-scheduled-planned", planned)
	require.NoError(t, repo.Create(ctx, news))

	due, err := repo.ListDue(ctx, now)
	require.NoError(t, err)
	require.Len(t, due, 1)

	ok, err := repo.PublishScheduled(ctx, due[0])
	require.NoError(t, err)
	require.True(t, ok, "a fresh due draft must be published")

	got, err := repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.Equal(t, models.StatusPublished, got.Status)
	require.NotNil(t, got.PublishedAt)
	assert.True(t, got.PublishedAt.Equal(planned),
		"published_at must be the planned time even when publishing is late")
	assert.Nil(t, got.PublishAt)

	remaining, err := repo.ListDue(ctx, now)
	require.NoError(t, err)
	assert.Empty(t, remaining, "a published article is no longer due")
}

func TestNewsRepo_ScheduledFlagsTakeEffectOnlyOnPublication(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	planned := time.Date(2026, time.December, 7, 7, 0, 0, 0, time.UTC)

	holder := publishedNews("scheduled-holder", planned.Add(-time.Hour))
	holder.MainEvent = true
	holder.Hero = true
	require.NoError(t, repo.Create(ctx, holder))

	scheduled := scheduledDraft("scheduled-with-flags", planned)
	scheduled.MainEvent = true
	scheduled.Hero = true
	require.NoError(t, repo.Create(ctx, scheduled))

	requireSinglePublishedMainEvent(t, repo, holder.ID)
	requireSinglePublishedHero(t, repo, holder.ID)

	got, err := repo.GetByID(ctx, scheduled.ID)
	require.NoError(t, err)
	requirePublishAtEqual(t, got, planned)
	assert.True(t, got.MainEvent, "a scheduled draft keeps its main_event flag")
	assert.True(t, got.Hero, "a scheduled draft keeps its hero flag")

	due, err := repo.ListDue(ctx, planned.Add(time.Hour))
	require.NoError(t, err)
	require.Len(t, due, 1)

	ok, err := repo.PublishScheduled(ctx, due[0])
	require.NoError(t, err)
	require.True(t, ok)

	requireSinglePublishedMainEvent(t, repo, scheduled.ID)
	requireSinglePublishedHero(t, repo, scheduled.ID)

	oldHolder, err := repo.GetByID(ctx, holder.ID)
	require.NoError(t, err)
	assert.False(t, oldHolder.MainEvent, "publication must clear the previous main event")
	assert.False(t, oldHolder.Hero, "publication must clear the previous hero")
}

func TestNewsRepo_PublishScheduledStaleSnapshotChangesNothing(t *testing.T) {
	tests := []struct {
		name    string
		deleted bool
	}{
		{name: "article edited after it was read"},
		{name: "article deleted after it was read", deleted: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := setupRepo(t)
			ctx := context.Background()
			planned := time.Date(2026, time.December, 7, 7, 0, 0, 0, time.UTC)

			holder := publishedNews("stale-holder", planned.Add(-time.Hour))
			holder.MainEvent = true
			holder.Hero = true
			require.NoError(t, repo.Create(ctx, holder))

			scheduled := scheduledDraft("stale-scheduled", planned)
			scheduled.MainEvent = true
			scheduled.Hero = true
			require.NoError(t, repo.Create(ctx, scheduled))

			due, err := repo.ListDue(ctx, planned.Add(time.Hour))
			require.NoError(t, err)
			require.Len(t, due, 1)
			snapshot := due[0]

			if tt.deleted {
				require.NoError(t, repo.Delete(ctx, snapshot.ID))
			} else {
				edited := *snapshot
				edited.Title = "Відредаговано після читання"
				edited.UpdatedAt = snapshot.UpdatedAt.Add(time.Hour)
				require.NoError(t, repo.Update(ctx, &edited))
			}

			ok, err := repo.PublishScheduled(ctx, snapshot)

			require.NoError(t, err)
			assert.False(t, ok, "a stale snapshot must not be published")
			requireSinglePublishedMainEvent(t, repo, holder.ID)
			requireSinglePublishedHero(t, repo, holder.ID)

			oldHolder, err := repo.GetByID(ctx, holder.ID)
			require.NoError(t, err)
			assert.True(t, oldHolder.MainEvent, "a stale publication must not clear the current main event")
			assert.True(t, oldHolder.Hero, "a stale publication must not clear the current hero")

			if tt.deleted {
				_, err := repo.GetByID(ctx, snapshot.ID)
				assert.True(t, errors.Is(err, errs.ErrNewsNotFound),
					"a deleted article must stay deleted, got %v", err)

				return
			}

			got, err := repo.GetByID(ctx, snapshot.ID)
			require.NoError(t, err)
			assert.Equal(t, models.StatusDraft, got.Status)
			assert.Nil(t, got.PublishedAt)
			requirePublishAtEqual(t, got, planned)
			assert.True(t, got.MainEvent, "the edited article must keep its main_event flag")
			assert.True(t, got.Hero, "the edited article must keep its hero flag")
		})
	}
}

func TestNewsRepo_ScheduledArticleHiddenFromPublicQueries(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.December, 7, 12, 0, 0, 0, time.UTC)

	scheduled := scheduledDraft("hidden-scheduled", base.Add(time.Hour))
	scheduled.Title = "Запланований заголовок"
	scheduled.MainEvent = true
	scheduled.Hero = true
	require.NoError(t, repo.Create(ctx, scheduled))

	holder := publishedNews("hidden-published-hero", base.Add(-time.Hour))
	holder.Hero = true
	require.NoError(t, repo.Create(ctx, holder))

	published, err := repo.ListPublished(ctx, models.ListFilter{Limit: 100})
	require.NoError(t, err)
	assert.NotContains(t, scheduledSlugs(published), scheduled.Slug,
		"a scheduled draft must be absent from the published list")

	found, err := repo.SearchPublished(ctx, "Запланований", models.LangUA, 10)
	require.NoError(t, err)
	assert.NotContains(t, scheduledSlugs(found), scheduled.Slug,
		"a scheduled draft must be absent from published search")

	hero, err := repo.GetHero(ctx, models.LangUA)
	require.NoError(t, err)
	require.NotNil(t, hero)
	assert.NotEqual(t, scheduled.ID, hero.ID,
		"a scheduled hero must not displace the current one before publication")

	feed, err := repo.ListHomeFeed(ctx, models.ListFilter{Limit: 100})
	require.NoError(t, err)
	assert.NotContains(t, scheduledSlugs(feed), scheduled.Slug,
		"a scheduled draft must be absent from the home feed")
}

// --- SEO fields, tags and photo credits ---

// These integration tests use setupPool, which truncates the news table. They
// only run when DATABASE_URL is explicitly set by the caller; never set it here.

// seoTranslationText is a translation text with every translatable new field filled.
func seoTranslationText(title string) models.TranslationText {
	return models.TranslationText{
		Title:           title,
		Description:     "Перекладений опис",
		Text:            "<p>Перекладений текст</p>",
		MetaDescription: "Перекладений SEO-опис",
		Tags:            []string{"Технології переклад", "Космос переклад"},
		CoverCaption:    "Перекладений підпис обкладинки",
		ImageCaptions:   []string{"Перекладений підпис 1", "Перекладений підпис 2"},
	}
}

// createSeoArticle seeds an article with two images and aligned captions and authors.
func createSeoArticle(
	t *testing.T,
	repo *newsrepo.NewsRepo,
	slug string,
	status models.Status,
	publishedAt time.Time,
) *models.News {
	t.Helper()

	news := newsFixture(slug, status, publishedAt)
	news.MetaDescription = "Оригінальний SEO-опис"
	news.Tags = []string{"Технології", "Космос"}
	news.Media.Cover.Caption = "Оригінальний підпис обкладинки"
	news.Media.Cover.Author = "Оригінальний автор обкладинки"
	news.Media.Images = testsupport.Photos([]string{
		"https://example.com/images/seo-01.jpg",
		"https://example.com/images/seo-02.jpg",
	}, []string{"Оригінальний підпис 1", "Оригінальний підпис 2"}, []string{"Оригінальний автор 1", "Оригінальний автор 2"})
	require.NoError(t, repo.Create(context.Background(), news))

	return news
}

// saveSeoText saves a hand-edited translation carrying every new field.
func saveSeoText(
	t *testing.T,
	repo *newsrepo.TranslationRepo,
	newsID uuid.UUID,
	lang models.Lang,
	text models.TranslationText,
) {
	t.Helper()

	require.NoError(t, repo.SaveTranslation(context.Background(), newsID, lang, text))
}

// requireNewsBySlug finds one result by slug.
func requireNewsBySlug(t *testing.T, items []*models.News, slug string) *models.News {
	t.Helper()

	for _, item := range items {
		if item.Slug == slug {
			return item
		}
	}

	t.Fatalf("article %q is missing from the results", slug)

	return nil
}

func TestNewsRepo_SeoFields_CreateUpdateGetBySlugRoundTrip(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	news := publishedNews("seo-round-trip", time.Now().UTC().Add(-time.Hour))
	news.MetaDescription = "Початковий SEO-опис"
	news.Tags = []string{"Технології", "Космос"}
	news.Media.Cover.Caption = "Початковий підпис обкладинки"
	news.Media.Cover.Author = "Початковий автор обкладинки"
	news.Media.Images = testsupport.Photos([]string{
		"https://example.com/images/seo-a.jpg",
		"https://example.com/images/seo-b.jpg",
	}, []string{"Перший підпис", "Другий підпис"}, []string{"Перший автор", "Другий автор"})
	require.NoError(t, repo.Create(ctx, news))

	got, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, "Початковий SEO-опис", got.MetaDescription)
	assert.Equal(t, []string{"Технології", "Космос"}, got.Tags)
	assert.Equal(t, "Початковий підпис обкладинки", got.Media.Cover.Caption)
	assert.Equal(t, "Початковий автор обкладинки", got.Media.Cover.Author)
	assert.Equal(t, []string{"Перший підпис", "Другий підпис"}, testsupport.PhotoCaptions(got.Media.Images))
	assert.Equal(t, []string{"Перший автор", "Другий автор"}, testsupport.PhotoAuthors(got.Media.Images))

	news.MetaDescription = "Оновлений SEO-опис"
	news.Tags = []string{"Політика", "Економіка"}
	news.Media.Cover.Caption = "Оновлений підпис обкладинки"
	news.Media.Cover.Author = "Оновлений автор обкладинки"
	news.Media.Images = testsupport.Photos(testsupport.PhotoURLs(news.Media.Images),
		[]string{"Оновлений підпис 1", "Оновлений підпис 2"}, []string{"Оновлений автор 1", "Оновлений автор 2"})
	require.NoError(t, repo.Update(ctx, news))

	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, "Оновлений SEO-опис", got.MetaDescription)
	assert.Equal(t, []string{"Політика", "Економіка"}, got.Tags)
	assert.Equal(t, "Оновлений підпис обкладинки", got.Media.Cover.Caption)
	assert.Equal(t, "Оновлений автор обкладинки", got.Media.Cover.Author)
	assert.Equal(t, []string{"Оновлений підпис 1", "Оновлений підпис 2"}, testsupport.PhotoCaptions(got.Media.Images))
	assert.Equal(t, []string{"Оновлений автор 1", "Оновлений автор 2"}, testsupport.PhotoAuthors(got.Media.Images))
}

func TestNewsRepo_SeoFields_EmptySlicesReadBackNonNil(t *testing.T) {
	tests := []struct {
		name   string
		slug   string
		values []string
	}{
		{"nil", "seo-empty-nil", nil},
		{"empty", "seo-empty-slice", []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := setupRepo(t)
			ctx := context.Background()

			news := draftNews(tt.slug)
			news.Tags = tt.values
			require.NoError(t, repo.Create(ctx, news))

			got, err := repo.GetBySlug(ctx, news.Slug)
			require.NoError(t, err)
			require.NotNil(t, got.Tags, "Tags must read back as a non-nil slice")
			assert.Len(t, got.Tags, 0)
			assert.Empty(t, got.Media.Images)
		})
	}
}

func TestNewsRepo_GetLocalizedBySlug_SeoFieldsTranslatedOrFallback(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()

	news := createSeoArticle(t, repo, "seo-localized-detail", models.StatusPublished,
		time.Now().UTC().Add(-time.Hour))
	text := seoTranslationText("Російський заголовок")
	saveSeoText(t, translations, news.ID, models.LangRU, text)

	ru, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
	require.NoError(t, err)
	assert.Equal(t, text.MetaDescription, ru.MetaDescription)
	assert.Equal(t, text.Tags, ru.Tags)
	assert.Equal(t, text.CoverCaption, ru.Media.Cover.Caption)
	assert.Equal(t, text.ImageCaptions, testsupport.PhotoCaptions(ru.Media.Images))
	assert.Equal(t, news.Media.Cover.Author, ru.Media.Cover.Author, "cover author is never translated")
	assert.Equal(t, testsupport.PhotoAuthors(news.Media.Images), testsupport.PhotoAuthors(ru.Media.Images), "image authors are never translated")

	en, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangEN)
	require.NoError(t, err)
	assert.Equal(t, news.MetaDescription, en.MetaDescription, "no done translation falls back to the original")
	assert.Equal(t, news.Tags, en.Tags)
	assert.Equal(t, news.Media.Cover.Caption, en.Media.Cover.Caption)
	assert.Equal(t, testsupport.PhotoCaptions(news.Media.Images), testsupport.PhotoCaptions(en.Media.Images))
	assert.Equal(t, news.Media.Cover.Author, en.Media.Cover.Author)
	assert.Equal(t, testsupport.PhotoAuthors(news.Media.Images), testsupport.PhotoAuthors(en.Media.Images))
}

func TestNewsRepo_ListPublished_SeoFieldsTranslatedOrFallback(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()

	news := createSeoArticle(t, repo, "seo-localized-list", models.StatusPublished,
		time.Now().UTC().Add(-time.Hour))
	text := seoTranslationText("Російський заголовок списку")
	saveSeoText(t, translations, news.ID, models.LangRU, text)

	ruItems, err := repo.ListPublished(ctx, models.ListFilter{Limit: 10, Lang: models.LangRU})
	require.NoError(t, err)
	ru := requireNewsBySlug(t, ruItems, news.Slug)
	assert.Equal(t, text.MetaDescription, ru.MetaDescription)
	assert.Equal(t, text.Tags, ru.Tags)
	assert.Equal(t, text.CoverCaption, ru.Media.Cover.Caption)
	assert.Equal(t, text.ImageCaptions, testsupport.PhotoCaptions(ru.Media.Images))
	assert.Equal(t, news.Media.Cover.Author, ru.Media.Cover.Author, "cover author is never translated")
	assert.Equal(t, testsupport.PhotoAuthors(news.Media.Images), testsupport.PhotoAuthors(ru.Media.Images), "image authors are never translated")

	enItems, err := repo.ListPublished(ctx, models.ListFilter{Limit: 10, Lang: models.LangEN})
	require.NoError(t, err)
	en := requireNewsBySlug(t, enItems, news.Slug)
	assert.Equal(t, news.MetaDescription, en.MetaDescription, "no done translation falls back to the original")
	assert.Equal(t, news.Tags, en.Tags)
	assert.Equal(t, news.Media.Cover.Caption, en.Media.Cover.Caption)
	assert.Equal(t, testsupport.PhotoCaptions(news.Media.Images), testsupport.PhotoCaptions(en.Media.Images))
	assert.Equal(t, news.Media.Cover.Author, en.Media.Cover.Author)
	assert.Equal(t, testsupport.PhotoAuthors(news.Media.Images), testsupport.PhotoAuthors(en.Media.Images))
}

func TestNewsRepo_GetLocalizedBySlug_ImageCaptionsNeedMatchingLength(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()

	news := createSeoArticle(t, repo, "seo-caption-length", models.StatusPublished,
		time.Now().UTC().Add(-time.Hour))
	text := seoTranslationText("Переклад з підписами")

	t.Run("shorter translation falls back to the original", func(t *testing.T) {
		mismatch := text
		mismatch.ImageCaptions = []string{"Лише один перекладений підпис"}
		saveSeoText(t, translations, news.ID, models.LangRU, mismatch)

		got, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
		require.NoError(t, err)
		assert.Equal(t, testsupport.PhotoCaptions(news.Media.Images), testsupport.PhotoCaptions(got.Media.Images),
			"a shorter translated caption list cannot be aligned with the images")
		assert.Equal(t, text.CoverCaption, got.Media.Cover.Caption,
			"the cover caption is a scalar and still comes from the translation")
	})

	t.Run("longer translation falls back to the original", func(t *testing.T) {
		mismatch := text
		mismatch.ImageCaptions = []string{"Раз", "Два", "Три"}
		saveSeoText(t, translations, news.ID, models.LangRU, mismatch)

		got, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
		require.NoError(t, err)
		assert.Equal(t, testsupport.PhotoCaptions(news.Media.Images), testsupport.PhotoCaptions(got.Media.Images),
			"a longer translated caption list cannot be aligned with the images")
	})

	t.Run("matching translation is used", func(t *testing.T) {
		saveSeoText(t, translations, news.ID, models.LangRU, text)

		got, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
		require.NoError(t, err)
		assert.Equal(t, text.ImageCaptions, testsupport.PhotoCaptions(got.Media.Images),
			"an aligned translated caption list replaces the original")
	})
}

func TestNewsRepo_SearchPublished_MatchesTagsExactlyIgnoringCase(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)

	tagged := publishedNews("search-tag-exact", base)
	tagged.Title = "Стаття без ключового слова в заголовку"
	tagged.Tags = []string{"Технології", "Космос"}

	substring := publishedNews("search-tag-substring", base.Add(time.Hour))
	substring.Title = "Зовсім інша стаття"
	substring.Tags = []string{"Космонавтика"}

	draft := newsFixture("search-tag-draft", models.StatusDraft, base.Add(2*time.Hour))
	draft.Title = "Чернетка без ключового слова"
	draft.Tags = []string{"Технології"}

	for _, news := range []*models.News{tagged, substring, draft} {
		require.NoError(t, repo.Create(ctx, news))
	}

	tests := []struct {
		name      string
		query     string
		wantSlugs []string
	}{
		{"exact tag ignoring case", "ТЕХНОЛОГІЇ", []string{"search-tag-exact"}},
		{"exact tag does not match a longer tag", "Космос", []string{"search-tag-exact"}},
		{"tag prefix is not a match", "Техн", []string{}},
		{"longer tag is found by its own exact value", "Космонавтика", []string{"search-tag-substring"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, err := repo.SearchPublished(ctx, tt.query, models.LangUA, 10)
			require.NoError(t, err)
			assert.Equal(t, tt.wantSlugs, searchResultSlugs(items),
				"query %q must match tags exactly, not as a substring", tt.query)
		})
	}
}

func TestNewsRepo_SearchPublished_UsesTranslatedTagsForLanguage(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()

	news := createSeoArticle(t, repo, "search-tag-translation", models.StatusPublished,
		time.Now().UTC().Add(-time.Hour))
	saveSeoText(t, translations, news.ID, models.LangRU, seoTranslationText("Перекладений заголовок пошуку"))

	tests := []struct {
		name  string
		query string
		lang  models.Lang
		want  []string
	}{
		{"translated tag", "Технології переклад", models.LangRU, []string{news.Slug}},
		{"translated tag ignoring case", "ТЕХНОЛОГІЇ ПЕРЕКЛАД", models.LangRU, []string{news.Slug}},
		{"original tag hidden by the done translation", "Технології", models.LangRU, []string{}},
		{"original tag used without a done translation", "Технології", models.LangEN, []string{news.Slug}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, err := repo.SearchPublished(ctx, tt.query, tt.lang, 10)
			require.NoError(t, err)
			assert.Equal(t, tt.want, searchResultSlugs(items))
		})
	}
}

func TestNewsRepo_Update_SeoTagsAndCaptionsRequeueAutomaticTranslation(t *testing.T) {
	tests := []struct {
		name   string
		slug   string
		change func(*models.News)
	}{
		{"tags", "seo-requeue-tags", func(n *models.News) {
			n.Tags = []string{"НовийТег"}
		}},
		{"cover caption", "seo-requeue-cover-caption", func(n *models.News) {
			n.Media.Cover.Caption = "Новий підпис обкладинки"
		}},
		{"image captions", "seo-requeue-image-captions", func(n *models.News) {
			n.Media.Images[0].Caption, n.Media.Images[1].Caption = "Новий підпис 1", "Новий підпис 2"
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, translations, pool := setupTranslationRepo(t)
			ctx := context.Background()
			news := createSeoArticle(t, repo, tt.slug, models.StatusDraft, time.Now().UTC())

			jobs, err := translations.ClaimTranslations(ctx, 10, time.Minute)
			require.NoError(t, err)
			require.Len(t, jobs, 2)
			for _, job := range jobs {
				stored, err := translations.CompleteTranslation(ctx, job, seoTranslationText("Автоматичний переклад"))
				require.NoError(t, err)
				require.True(t, stored)
			}

			manualLang := jobs[1].To
			saveSeoText(t, translations, news.ID, manualLang, seoTranslationText("Вручну виправлений переклад"))
			autoLang := jobs[0].To

			before := translationRows(t, pool, news.ID)
			require.Equal(t, models.TranslationDone, before[autoLang].status)
			require.False(t, before[autoLang].manual)
			require.Equal(t, models.TranslationDone, before[manualLang].status)
			require.True(t, before[manualLang].manual)

			changed := *news
			tt.change(&changed)
			require.NoError(t, repo.Update(ctx, &changed))

			after := translationRows(t, pool, news.ID)
			assert.Equal(t, models.TranslationPending, after[autoLang].status,
				"changing only %s must re-queue the automatic translation", tt.name)
			assert.Zero(t, after[autoLang].attempts)
			assert.Equal(t, models.TranslationDone, after[manualLang].status,
				"a manual translation must stay done")
		})
	}
}

func TestTranslationRepo_SaveTranslationAndListTranslations_CarrySeoFields(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()
	news := createSeoArticle(t, repo, "translation-seo-round-trip", models.StatusDraft, time.Now().UTC())
	text := seoTranslationText("Перекладений заголовок")

	saveSeoText(t, translations, news.ID, models.LangRU, text)

	rows, err := translations.ListTranslations(ctx, []uuid.UUID{news.ID})
	require.NoError(t, err)
	require.Contains(t, rows, news.ID)
	require.Contains(t, rows[news.ID], models.LangRU)
	got := rows[news.ID][models.LangRU]
	require.NotNil(t, got)
	assert.Equal(t, text.MetaDescription, got.MetaDescription)
	assert.Equal(t, text.Tags, got.Tags)
	require.NotNil(t, got.Tags, "Tags must read back as a non-nil slice")
	assert.Equal(t, text.CoverCaption, got.CoverCaption)
	assert.Equal(t, text.ImageCaptions, got.ImageCaptions)
	require.NotNil(t, got.ImageCaptions, "ImageCaptions must read back as a non-nil slice")
}

func TestTranslationRepo_ClaimTranslations_SourceCarriesSeoFields(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()
	news := createSeoArticle(t, repo, "claim-seo-source", models.StatusDraft, time.Now().UTC())
	setRowDue(t, pool, news.ID, models.LangEN, time.Now().Add(time.Hour))

	jobs, err := translations.ClaimTranslations(ctx, 1, time.Minute)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	assert.Equal(t, models.LangRU, jobs[0].To)
	assert.Equal(t, news.MetaDescription, jobs[0].Source.MetaDescription)
	assert.Equal(t, news.Tags, jobs[0].Source.Tags)
	assert.Equal(t, news.Media.Cover.Caption, jobs[0].Source.CoverCaption)
	assert.Equal(t, testsupport.PhotoCaptions(news.Media.Images), jobs[0].Source.ImageCaptions)
}

func TestTranslationRepo_CompleteTranslation_StoresSeoFields(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()
	news := createSeoArticle(t, repo, "complete-seo-fields", models.StatusDraft, time.Now().UTC())

	jobs, err := translations.ClaimTranslations(ctx, 1, time.Minute)
	require.NoError(t, err)
	require.Len(t, jobs, 1)

	text := seoTranslationText("Готовий переклад")
	stored, err := translations.CompleteTranslation(ctx, jobs[0], text)
	require.NoError(t, err)
	require.True(t, stored)

	rows, err := translations.ListTranslations(ctx, []uuid.UUID{news.ID})
	require.NoError(t, err)
	require.Contains(t, rows, news.ID)
	require.Contains(t, rows[news.ID], jobs[0].To)
	got := rows[news.ID][jobs[0].To]
	require.NotNil(t, got)
	assert.Equal(t, models.TranslationDone, got.Status)
	assert.False(t, got.Manual)
	assert.Equal(t, text.MetaDescription, got.MetaDescription)
	assert.Equal(t, text.Tags, got.Tags)
	assert.Equal(t, text.CoverCaption, got.CoverCaption)
	assert.Equal(t, text.ImageCaptions, got.ImageCaptions)
}

// --- Rich text and the video caption ---

// These integration tests use setupPool, which truncates the news table. They
// only run when DATABASE_URL is explicitly set by the caller; never set it here.

// legacySourceHashSQL is the source hash as computed before video captions existed.
const legacySourceHashSQL = `md5(n.language || chr(31) || n.title || chr(31) || n.tab_title || chr(31) ||
	n.description || chr(31) || n.text || chr(31) || n.meta_description || chr(31) ||
	array_to_string(n.tags, chr(30)) || chr(31) || n.cover_caption || chr(31) ||
	array_to_string(n.image_captions, chr(30)))`

func captionedNews(slug string) *models.News {
	news := draftNews(slug)
	news.Text = "<h2>Розділ</h2><p><strong>Текст</strong></p>"
	news.TextFormat = models.TextFormatHTML
	news.Media.Video = &models.Video{Kind: models.VideoKindEmbed, URL: "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ"}
	news.Media.Video.Caption = "Підпис відео"

	return news
}

func storedRichText(t *testing.T, pool *pgxpool.Pool, newsID uuid.UUID) (text, format, caption string) {
	t.Helper()

	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT text, text_format, video_caption FROM news WHERE id = $1`, newsID).Scan(&text, &format, &caption))

	return text, format, caption
}

func storedTranslationRichText(
	t *testing.T,
	pool *pgxpool.Pool,
	newsID uuid.UUID,
	lang models.Lang,
) (format, caption string) {
	t.Helper()

	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT text_format, video_caption FROM news_translations WHERE news_id = $1 AND lang = $2`,
		newsID, string(lang)).Scan(&format, &caption))

	return format, caption
}

func TestNewsRepo_RichTextAndVideoCaptionRoundTrip(t *testing.T) {
	repo, _, pool := setupTranslationRepo(t)
	ctx := context.Background()
	news := captionedNews("rich-round-trip")
	require.NoError(t, repo.Create(ctx, news))

	got, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, news.Text, got.Text)
	assert.Equal(t, models.TextFormatHTML, got.TextFormat)
	assert.Equal(t, "Підпис відео", got.Media.Video.Caption)

	got.Media.Video.Caption = "Новий підпис"
	require.NoError(t, repo.Update(ctx, got))
	_, format, caption := storedRichText(t, pool, news.ID)
	assert.Equal(t, "html", format)
	assert.Equal(t, "Новий підпис", caption)
}

func TestNewsRepo_LegacyPlainTextIsNormalizedOnReadOnly(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()
	const raw = "Перший <script>alert(1)</script> & другий\nрядок\n\nАбзац"
	const want = "<p>Перший &lt;script&gt;alert(1)&lt;/script&gt; &amp; другий<br>рядок</p><p>Абзац</p>"
	news := draftNews("rich-legacy")
	news.Text = raw
	require.NoError(t, repo.Create(ctx, news))
	saveText(t, translations, news.ID, models.LangRU, "Переклад")
	_, err := pool.Exec(ctx, `UPDATE news_translations SET manual = FALSE WHERE news_id = $1 AND lang = 'ru'`, news.ID)
	require.NoError(t, err)

	got, err := repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.Equal(t, want, got.Text)
	assert.Equal(t, models.TextFormatHTML, got.TextFormat)

	require.NoError(t, repo.Update(ctx, news), "an unchanged original must not requeue translations")
	row := translationRows(t, pool, news.ID)[models.LangRU]
	assert.Equal(t, models.TranslationDone, row.status)
	var wantHash string
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT `+legacySourceHashSQL+` FROM news n WHERE n.id = $1`, news.ID).Scan(&wantHash))
	assert.Equal(t, wantHash, row.sourceHash, "an empty caption must leave the hash as before")
	text, format, _ := storedRichText(t, pool, news.ID)
	assert.Equal(t, raw, text, "the stored legacy text must not be rewritten")
	assert.Equal(t, "plain", format)

	jobs, err := translations.ClaimTranslations(ctx, 10, time.Minute)
	require.NoError(t, err)
	require.NotEmpty(t, jobs)
	assert.Equal(t, want, jobs[0].Source.Text)
}

func TestNewsRepo_UpdateKeepsPlainStorageUnlessTheTextChanges(t *testing.T) {
	const raw = "Перший & другий\nрядок\n\nАбзац"
	tests := []struct {
		name       string
		slug       string
		stored     string
		text       string
		wantText   string
		wantFormat string
		wantStatus models.TranslationStatus
	}{
		{
			name:       "normalized form of the stored text",
			slug:       "rich-plain-kept",
			stored:     raw,
			text:       richtext.SanitizeHTML(richtext.PlainToHTML(raw)),
			wantText:   raw,
			wantFormat: "plain",
			wantStatus: models.TranslationDone,
		},
		{
			name:       "paragraph ending in a space",
			slug:       "rich-plain-trailing-space",
			stored:     "a \n\nb",
			text:       richtext.SanitizeHTML(richtext.PlainToHTML("a \n\nb")),
			wantText:   "a \n\nb",
			wantFormat: "plain",
			wantStatus: models.TranslationDone,
		},
		{
			name:       "indented later paragraph",
			slug:       "rich-plain-indented",
			stored:     "a\n\n  b",
			text:       richtext.SanitizeHTML(richtext.PlainToHTML("a\n\n  b")),
			wantText:   "a\n\n  b",
			wantFormat: "plain",
			wantStatus: models.TranslationDone,
		},
		{
			name:       "paragraph ending in a non-breaking space",
			slug:       "rich-plain-trailing-nbsp",
			stored:     "a\u00a0\n\nb",
			text:       richtext.SanitizeHTML(richtext.PlainToHTML("a\u00a0\n\nb")),
			wantText:   "a\u00a0\n\nb",
			wantFormat: "plain",
			wantStatus: models.TranslationDone,
		},
		{
			name:       "edited text",
			slug:       "rich-plain-edited",
			stored:     raw,
			text:       "<p>Новий текст</p>",
			wantText:   "<p>Новий текст</p>",
			wantFormat: "html",
			wantStatus: models.TranslationPending,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, translations, pool := setupTranslationRepo(t)
			ctx := context.Background()
			news := draftNews(tt.slug)
			news.Text = tt.stored
			require.NoError(t, repo.Create(ctx, news))
			saveText(t, translations, news.ID, models.LangRU, "Переклад")
			_, err := pool.Exec(ctx,
				`UPDATE news_translations SET manual = FALSE WHERE news_id = $1 AND lang = 'ru'`, news.ID)
			require.NoError(t, err)

			changed := *news
			changed.Text = tt.text
			changed.TextFormat = models.TextFormatHTML
			changed.Hero = true
			require.NoError(t, repo.Update(ctx, &changed))

			text, format, _ := storedRichText(t, pool, news.ID)
			assert.Equal(t, tt.wantText, text)
			assert.Equal(t, tt.wantFormat, format)
			assert.Equal(t, tt.wantStatus, translationRows(t, pool, news.ID)[models.LangRU].status)
		})
	}
}

func TestNewsRepo_LocalizedTextAndCaptionFallBackToOriginal(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()
	news := captionedNews("rich-localized")
	require.NoError(t, repo.Create(ctx, news))

	fallback, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
	require.NoError(t, err)
	assert.Equal(t, news.Text, fallback.Text)
	assert.Equal(t, news.Media.Video.Caption, fallback.Media.Video.Caption)

	require.NoError(t, translations.SaveTranslation(ctx, news.ID, models.LangRU, models.TranslationText{
		Title: "Заголовок", Text: "<p><em>Перевод</em></p>", VideoCaption: "Подпись",
	}))

	localized, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
	require.NoError(t, err)
	assert.Equal(t, "<p><em>Перевод</em></p>", localized.Text)
	assert.Equal(t, models.TextFormatHTML, localized.TextFormat)
	assert.Equal(t, "Подпись", localized.Media.Video.Caption)
}

func TestTranslationRepo_VideoCaptionPipelineAndRemoval(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()
	news := captionedNews("rich-caption")
	require.NoError(t, repo.Create(ctx, news))

	jobs, err := translations.ClaimTranslations(ctx, 10, time.Minute)
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	for _, job := range jobs {
		assert.Equal(t, "Підпис відео", job.Source.VideoCaption)
		assert.Equal(t, news.Text, job.Source.Text)
	}

	stored, err := translations.CompleteTranslation(ctx, jobs[0], models.TranslationText{
		Title: "Auto", Text: "<p>Auto</p>", VideoCaption: "Auto caption",
	})
	require.NoError(t, err)
	require.True(t, stored)
	require.NoError(t, translations.SaveTranslation(ctx, news.ID, jobs[1].To, models.TranslationText{
		Title: "Manual", Text: "<p>Manual</p>", VideoCaption: "Manual caption",
	}))

	rows, err := translations.ListTranslations(ctx, []uuid.UUID{news.ID})
	require.NoError(t, err)
	assert.Equal(t, "Auto caption", rows[news.ID][jobs[0].To].VideoCaption)
	assert.Equal(t, "Manual caption", rows[news.ID][jobs[1].To].VideoCaption)
	for _, job := range jobs {
		format, _ := storedTranslationRichText(t, pool, news.ID, job.To)
		assert.Equal(t, "html", format)
	}

	removed := *news
	removed.Media.Video = nil
	require.NoError(t, repo.Update(ctx, &removed))

	for _, job := range jobs {
		_, caption := storedTranslationRichText(t, pool, news.ID, job.To)
		assert.Empty(t, caption, "removing the video must clear the %s caption", job.To)
	}
}

func TestTranslationRepo_ChangingVideoCaptionRequeuesAutomaticRows(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()
	news := captionedNews("rich-caption-hash")
	require.NoError(t, repo.Create(ctx, news))
	saveText(t, translations, news.ID, models.LangRU, "Переклад")
	_, err := pool.Exec(ctx, `UPDATE news_translations SET manual = FALSE WHERE news_id = $1 AND lang = 'ru'`, news.ID)
	require.NoError(t, err)

	changed := *news
	changed.Media.Video.Caption = "Інший підпис"
	require.NoError(t, repo.Update(ctx, &changed))

	assert.Equal(t, models.TranslationPending, translationRows(t, pool, news.ID)[models.LangRU].status)
}

func TestNewsRepo_VideoCaptionCheckConstraint(t *testing.T) {
	repo, _, _ := setupTranslationRepo(t)
	news := captionedNews("rich-caption-long")
	news.Media.Video.Caption = strings.Repeat("ж", 301)

	require.Error(t, repo.Create(context.Background(), news))
}

const (
	photoMarker1 = `<figure data-photo="1"></figure>`
	photoMarker2 = `<figure data-photo="2"></figure>`

	telegramMarker = `<figure data-telegram="mandat_ua/1969"></figure>`
)

func TestTranslationRepo_ClaimedSourceHasNoPhotoMarkers(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()
	news := draftNews("photo-claim")
	news.Text = photoMarker1 + "<p>Перший</p>" + photoMarker2 + telegramMarker + "<p>Другий</p>"
	news.TextFormat = models.TextFormatHTML
	require.NoError(t, repo.Create(ctx, news))

	jobs, err := translations.ClaimTranslations(ctx, 10, time.Minute)

	require.NoError(t, err)
	require.Len(t, jobs, 2)
	for _, job := range jobs {
		assert.Equal(t, "<p>Перший</p><p>Другий</p>", job.Source.Text)
	}
}

func TestNewsRepo_PhotoMarkersDoNotRequeueTranslations(t *testing.T) {
	const plain = "<p>Перший</p><p>Другий</p>"
	tests := []struct {
		name string
		slug string
		from string
		to   string
		want models.TranslationStatus
	}{
		{"added", "photo-add", plain, "<p>Перший</p>" + photoMarker1 + "<p>Другий</p>", models.TranslationDone},
		{"moved", "photo-move", photoMarker1 + plain, plain + photoMarker1, models.TranslationDone},
		{"removed", "photo-remove", plain + photoMarker1, plain, models.TranslationDone},
		{"telegram added", "tg-add", plain, "<p>Перший</p>" + telegramMarker + "<p>Другий</p>", models.TranslationDone},
		{"telegram moved", "tg-move", telegramMarker + plain, plain + telegramMarker, models.TranslationDone},
		{"telegram removed", "tg-remove", plain + telegramMarker, plain, models.TranslationDone},
		{"text changed", "photo-text", photoMarker1 + plain, photoMarker1 + "<p>Новий</p>", models.TranslationPending},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, translations, pool := setupTranslationRepo(t)
			ctx := context.Background()
			news := draftNews(tt.slug)
			news.Text = tt.from
			news.TextFormat = models.TextFormatHTML
			require.NoError(t, repo.Create(ctx, news))
			saveText(t, translations, news.ID, models.LangRU, "Переклад")
			_, err := pool.Exec(ctx,
				`UPDATE news_translations SET manual = FALSE WHERE news_id = $1 AND lang = 'ru'`, news.ID)
			require.NoError(t, err)

			changed := *news
			changed.Text = tt.to
			require.NoError(t, repo.Update(ctx, &changed))

			assert.Equal(t, tt.want, translationRows(t, pool, news.ID)[models.LangRU].status)
			text, _, _ := storedRichText(t, pool, news.ID)
			assert.Equal(t, tt.to, text, "the original keeps its markers")
		})
	}
}

func TestNewsRepo_TranslatedReadsGetTheOriginalPhotoMarkers(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()
	news := publishedNews("photo-localized", time.Now().UTC().Add(-time.Hour))
	news.Hero = true
	news.Text = "<p>Перший</p>" + photoMarker1 + telegramMarker + "<p>Другий</p>"
	news.TextFormat = models.TextFormatHTML
	require.NoError(t, repo.Create(ctx, news))
	require.NoError(t, translations.SaveTranslation(ctx, news.ID, models.LangRU, models.TranslationText{
		Title: "Заголовок", Text: "<p>Первый</p><p>Второй</p>",
	}))
	want := "<p>Первый</p>" + photoMarker1 + telegramMarker + "<p>Второй</p>"

	detail, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
	require.NoError(t, err)
	assert.Equal(t, want, detail.Text)

	list, err := repo.ListPublished(ctx, models.ListFilter{Limit: 10, Lang: models.LangRU})
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, want, list[0].Text)

	hero, err := repo.GetHero(ctx, models.LangRU)
	require.NoError(t, err)
	require.NotNil(t, hero)
	assert.Equal(t, want, hero.Text)

	for _, lang := range []models.Lang{models.LangUA, models.LangEN} {
		original, err := repo.GetLocalizedBySlug(ctx, news.Slug, lang)
		require.NoError(t, err)
		assert.Equal(t, news.Text, original.Text, "%s shows the original with its own markers", lang)
	}
}

func TestNewsRepo_PlacingPhotosBetweenLinesDoesNotRequeueTranslations(t *testing.T) {
	const (
		legacy      = "Перший\nДругий\nТретій"
		lines       = "<p>Перший<br>Другий<br>Третій</p>"
		afterFirst  = "<p>Перший</p>" + photoMarker1 + "<p>Другий<br>Третій</p>"
		afterSecond = "<p>Перший<br>Другий</p>" + photoMarker1 + "<p>Третій</p>"
		removed     = "<p>Перший<br>Другий</p><p>Третій</p>"
		reworded    = "<p>Перший</p>" + photoMarker1 + "<p>Інший<br>Третій</p>"
		translated  = "<p>Первый<br>Второй<br>Третий</p>"
		read1       = "<p>Первый</p>" + photoMarker1 + "<p>Второй<br>Третий</p>"
		read2       = "<p>Первый<br>Второй</p>" + photoMarker1 + "<p>Третий</p>"
		withPost    = "<p>Перший</p>" + telegramMarker + "<p>Другий<br>Третій</p>"
		readPost    = "<p>Первый</p>" + telegramMarker + "<p>Второй<br>Третий</p>"
	)
	const (
		done    = models.TranslationDone
		pending = models.TranslationPending
	)

	tests := []struct {
		name     string
		slug     string
		from     string
		format   models.TextFormat
		to       string
		newTitle string
		// The row before the save: its status, and whether it was made from an older original.
		status models.TranslationStatus
		stale  bool
		want   models.TranslationStatus
		read   string // the localized text, checked for a done translation
	}{
		{"legacy plain text", "split-plain", legacy, models.TextFormatPlain, afterFirst, "", done, false, done, read1},
		{"html line breaks", "split-html", lines, models.TextFormatHTML, afterSecond, "", done, false, done, read2},
		{"moved", "split-move", afterFirst, models.TextFormatHTML, afterSecond, "", done, false, done, read2},
		{"removed", "split-remove", afterSecond, models.TextFormatHTML, removed, "", done, false, done, ""},
		{"telegram post", "split-tg", lines, models.TextFormatHTML, withPost, "", done, false, done, readPost},
		{"telegram post removed", "split-tg-remove", withPost, models.TextFormatHTML,
			"<p>Перший</p><p>Другий<br>Третій</p>", "", done, false, done, ""},
		{"with a new title", "split-title", lines, models.TextFormatHTML, afterFirst, "Новий", done, false, pending, ""},
		{"with a new word", "split-word", lines, models.TextFormatHTML, reworded, "", done, false, pending, ""},
		{"already stale", "split-stale", lines, models.TextFormatHTML, afterFirst, "", done, true, pending, ""},
		{"already pending", "split-pending", lines, models.TextFormatHTML, afterFirst, "", pending, false, pending, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, translations, pool := setupTranslationRepo(t)
			ctx := context.Background()
			news := draftNews(tt.slug)
			news.Text = tt.from
			news.TextFormat = tt.format
			require.NoError(t, repo.Create(ctx, news))
			require.NoError(t, translations.SaveTranslation(ctx, news.ID, models.LangRU, models.TranslationText{
				Title: "Заголовок", Text: translated,
			}))
			_, err := pool.Exec(ctx, `UPDATE news_translations SET manual = FALSE, status = $2,
				source_hash = CASE WHEN $3 THEN 'stale' ELSE source_hash END
				WHERE news_id = $1 AND lang = 'ru'`, news.ID, string(tt.status), tt.stale)
			require.NoError(t, err)

			changed := *news
			changed.Text = tt.to
			changed.TextFormat = models.TextFormatHTML
			if tt.newTitle != "" {
				changed.Title = tt.newTitle
			}
			require.NoError(t, repo.Update(ctx, &changed))
			assert.Equal(t, tt.want, translationRows(t, pool, news.ID)[models.LangRU].status, "after the save")

			flagged := changed
			flagged.Hero = true
			require.NoError(t, repo.Update(ctx, &flagged))
			assert.Equal(t, tt.want, translationRows(t, pool, news.ID)[models.LangRU].status,
				"after a later unrelated change")

			if tt.read != "" {
				got, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
				require.NoError(t, err)
				assert.Equal(t, tt.read, got.Text)
			}
		})
	}
}

// --- Browser tab title ---

// These integration tests use setupPool, which truncates the news table. They
// only run when DATABASE_URL is explicitly set by the caller; never set it here.

func tabTitleOfTranslation(t *testing.T, pool *pgxpool.Pool, newsID uuid.UUID, lang models.Lang) (title, tabTitle string) {
	t.Helper()

	err := pool.QueryRow(context.Background(), `
		SELECT title, tab_title FROM news_translations WHERE news_id = $1 AND lang = $2`,
		newsID, string(lang)).Scan(&title, &tabTitle)
	require.NoError(t, err)

	return title, tabTitle
}

func TestNewsRepo_TabTitleRoundTripAndLocalizedFallback(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()

	news := draftNews("tab-localized")
	news.TabTitle = "Оригінальна вкладка"
	require.NoError(t, repo.Create(ctx, news))

	got, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, "Оригінальна вкладка", got.TabTitle)

	updated := *news
	updated.TabTitle = "Оновлена вкладка"
	require.NoError(t, repo.Update(ctx, &updated))

	byID, err := repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.Equal(t, "Оновлена вкладка", byID.TabTitle)

	require.NoError(t, translations.SaveTranslation(ctx, news.ID, models.LangRU, models.TranslationText{
		Title:    "Російський заголовок",
		TabTitle: "Російська вкладка",
	}))
	require.NoError(t, translations.SaveTranslation(ctx, news.ID, models.LangEN, models.TranslationText{
		Title:    "English title",
		TabTitle: "",
	}))

	ru, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangRU)
	require.NoError(t, err)
	assert.Equal(t, "Російська вкладка", ru.TabTitle)

	en, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangEN)
	require.NoError(t, err)
	assert.Equal(t, "", en.TabTitle, "a done translation with an empty tab_title keeps it empty for its language")
	assert.Equal(t, "English title", en.Title)
	assert.Equal(t, "English title — МАНДАТ", site.ArticleMeta("", en, nil).Title,
		"an empty translated tab_title falls back to that language's own headline")

	ua, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangUA)
	require.NoError(t, err)
	assert.Equal(t, "Оновлена вкладка", ua.TabTitle, "without a done translation the original tab_title is used")

	listed, err := repo.ListPublished(ctx, models.ListFilter{Limit: 10, Lang: models.LangRU})
	require.NoError(t, err)
	assert.Empty(t, listed, "article is still a draft")

	published := *byID
	published.Status = models.StatusPublished
	now := time.Now().UTC()
	published.PublishedAt = &now
	published.UpdatedAt = now
	require.NoError(t, repo.Update(ctx, &published))

	listed, err = repo.ListPublished(ctx, models.ListFilter{Limit: 10, Lang: models.LangRU})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "Російська вкладка", listed[0].TabTitle)
}

func TestTranslationRepo_TabTitleListSaveClaimComplete(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()

	news := draftNews("tab-pipeline")
	news.TabTitle = "Оригінал вкладки"
	require.NoError(t, repo.Create(ctx, news))

	jobs, err := translations.ClaimTranslations(ctx, 10, time.Minute)
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	for _, job := range jobs {
		assert.Equal(t, "Оригінал вкладки", job.Source.TabTitle,
			"the claimed job must carry the original tab_title")
		assert.NotEmpty(t, job.SourceHash)
	}

	target := jobs[0]
	stored, err := translations.CompleteTranslation(ctx, target, models.TranslationText{
		Title:    "Перекладений заголовок",
		TabTitle: "Вкладка перекладу",
	})
	require.NoError(t, err)
	assert.True(t, stored)

	title, tabTitle := tabTitleOfTranslation(t, pool, news.ID, target.To)
	assert.Equal(t, "Перекладений заголовок", title)
	assert.Equal(t, "Вкладка перекладу", tabTitle)

	manualLang := jobs[1].To
	require.NoError(t, translations.SaveTranslation(ctx, news.ID, manualLang, models.TranslationText{
		Title:    "Ручний переклад",
		TabTitle: "Ручна вкладка",
	}))
	title, tabTitle = tabTitleOfTranslation(t, pool, news.ID, manualLang)
	assert.Equal(t, "Ручний переклад", title)
	assert.Equal(t, "Ручна вкладка", tabTitle)

	rows, err := translations.ListTranslations(ctx, []uuid.UUID{news.ID})
	require.NoError(t, err)
	require.Contains(t, rows, news.ID)
	require.Contains(t, rows[news.ID], target.To)
	assert.Equal(t, "Вкладка перекладу", rows[news.ID][target.To].TabTitle)
	assert.Equal(t, "Ручна вкладка", rows[news.ID][manualLang].TabTitle)
}

func TestTranslationRepo_ChangingTabTitleRequeuesAutomaticRowsOnly(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()

	news := draftNews("tab-requeue")
	news.TabTitle = "Перша вкладка"
	require.NoError(t, repo.Create(ctx, news))

	require.NoError(t, translations.SaveTranslation(ctx, news.ID, models.LangRU, models.TranslationText{
		Title:    "Ручний переклад",
		TabTitle: "Ручна вкладка",
	}))
	_, err := pool.Exec(ctx, `
		UPDATE news_translations SET status = 'done', manual = FALSE,
			title = 'Автоматичний переклад', tab_title = 'Автоматична вкладка'
		WHERE news_id = $1 AND lang = 'en'`, news.ID)
	require.NoError(t, err)

	changed := *news
	changed.TabTitle = "Друга вкладка"
	require.NoError(t, repo.Update(ctx, &changed))

	var enStatus models.TranslationStatus
	var enManual bool
	var enTitle, enTabTitle string
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT status, manual, title, tab_title FROM news_translations
		WHERE news_id = $1 AND lang = 'en'`, news.ID).Scan(&enStatus, &enManual, &enTitle, &enTabTitle))
	assert.Equal(t, models.TranslationPending, enStatus,
		"changing tab_title changes the source hash and requeues automatic translations")
	assert.False(t, enManual)

	ruTitle, ruTabTitle := tabTitleOfTranslation(t, pool, news.ID, models.LangRU)
	assert.Equal(t, "Ручний переклад", ruTitle)
	assert.Equal(t, "Ручна вкладка", ruTabTitle, "a manual translation keeps its text and tab title")
}

func TestNewsRepo_TabTitleCheckConstraint(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()

	news := draftNews("tab-too-long")
	news.TabTitle = strings.Repeat("ж", 121)
	err := repo.Create(ctx, news)
	require.Error(t, err, "the database must reject a tab_title longer than 120 characters")

	article := draftNews("tab-translation-too-long")
	require.NoError(t, repo.Create(ctx, article))
	err = translations.SaveTranslation(ctx, article.ID, models.LangRU, models.TranslationText{
		Title:    "Заголовок",
		TabTitle: strings.Repeat("ж", 121),
	})
	require.Error(t, err, "the database must reject a translation tab_title longer than 120 characters")
}

// --- Sitemap ---

func TestNewsRepo_ListPublishedSitemap_HeadlinesAndDates(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()
	published := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)

	news := publishedNews("sitemap-translated", published)
	require.NoError(t, repo.Create(ctx, news))
	saveText(t, translations, news.ID, models.LangEN, "English headline")
	require.NoError(t, repo.Create(ctx, draftNews("sitemap-draft")))

	entries, err := repo.ListPublishedSitemap(ctx)
	require.NoError(t, err)

	require.Len(t, entries, 1)
	entry := entries[0]
	assert.Equal(t, []models.Lang{models.LangUA, models.LangEN}, entry.Langs)
	assert.Equal(t, map[models.Lang]string{
		models.LangUA: news.Title, models.LangEN: "English headline",
	}, entry.Titles)
	require.NotNil(t, entry.PublishedAt)
	assert.True(t, published.Equal(*entry.PublishedAt))
	assert.True(t, entry.UpdatedAt.After(published), "a later translation moves lastmod")
}

func TestNewsRepo_ListPublishedSitemap_WithoutTranslations(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	published := time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)
	require.NoError(t, repo.Create(ctx, publishedNews("sitemap-plain", published)))

	entries, err := repo.ListPublishedSitemap(ctx)
	require.NoError(t, err)

	require.Len(t, entries, 1)
	assert.Equal(t, []models.Lang{models.LangUA}, entries[0].Langs)
	assert.True(t, published.Equal(entries[0].UpdatedAt))
}

// --- Article author ---

func TestNewsRepo_CreateAndUpdate_PersistAuthor(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	news := draftNews("author-round-trip")
	news.Author = "Олена Петренко"
	require.NoError(t, repo.Create(ctx, news))

	got, err := repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.Equal(t, "Олена Петренко", got.Author)

	for _, author := range []string{"Іван Франко", ""} {
		news.Author = author
		require.NoError(t, repo.Update(ctx, news))

		got, err = repo.GetByID(ctx, news.ID)
		require.NoError(t, err)
		assert.Equal(t, author, got.Author)
	}
}

func TestNewsRepo_GetLocalizedBySlug_KeepsAuthorOfTranslatedArticle(t *testing.T) {
	repo, translations, _ := setupTranslationRepo(t)
	ctx := context.Background()
	news := publishedNews("author-localized", time.Now().UTC())
	news.Author = "Олена Петренко"
	require.NoError(t, repo.Create(ctx, news))
	saveText(t, translations, news.ID, models.LangEN, "English headline")

	got, err := repo.GetLocalizedBySlug(ctx, news.Slug, models.LangEN)

	require.NoError(t, err)
	assert.Equal(t, "English headline", got.Title)
	assert.Equal(t, "Олена Петренко", got.Author)
}

func TestNewsRepo_Update_AuthorDoesNotRequeueTranslations(t *testing.T) {
	repo, translations, pool := setupTranslationRepo(t)
	ctx := context.Background()
	news := createSeoArticle(t, repo, "author-no-requeue", models.StatusDraft, time.Now().UTC())

	jobs, err := translations.ClaimTranslations(ctx, 10, time.Minute)
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	for _, job := range jobs {
		stored, err := translations.CompleteTranslation(ctx, job, seoTranslationText("Переклад"))
		require.NoError(t, err)
		require.True(t, stored)
	}
	before := translationRows(t, pool, news.ID)

	changed := *news
	changed.Author = "Олена Петренко"
	require.NoError(t, repo.Update(ctx, &changed))

	after := translationRows(t, pool, news.ID)
	require.Len(t, after, 2)
	for lang, row := range after {
		assert.Equal(t, models.TranslationDone, row.status, lang)
		assert.Equal(t, before[lang].sourceHash, row.sourceHash, lang)
	}
}
