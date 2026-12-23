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
		news.Language, news.Status, news.MainEvent, news.CoverURL, news.PublishedAt,
		news.CreatedAt, news.UpdatedAt,
	)

	return err
}

func TestNewsRepo_CreateAndGetByID(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()

	news := draftNews("uryad-skhalyv-biudzhet")
	news.CoverURL = "https://example.com/cover.jpg"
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
	assert.Equal(t, "https://example.com/cover.jpg", got.CoverURL)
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
			news.Video = tt.video
			require.NoError(t, repo.Create(ctx, news))

			got, err := repo.GetBySlug(ctx, tt.slug)
			require.NoError(t, err)
			if tt.video == nil {
				assert.Nil(t, got.Video, "nil Video must stay nil after Create/GetBySlug")
				return
			}

			require.NotNil(t, got.Video, "Video must survive Create/GetBySlug")
			assert.Equal(t, tt.video.Kind, got.Video.Kind)
			assert.Equal(t, tt.video.URL, got.Video.URL)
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
	assert.Nil(t, got.Video, "fresh article must have no video")

	news.Video = &models.Video{
		Kind: models.VideoKindFile,
		URL:  "https://example.com/videos/article.mp4",
	}
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	require.NotNil(t, got.Video, "update must persist setting a file video")
	assert.Equal(t, models.VideoKindFile, got.Video.Kind)
	assert.Equal(t, "https://example.com/videos/article.mp4", got.Video.URL)

	news.Video = &models.Video{
		Kind: models.VideoKindEmbed,
		URL:  "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ",
	}
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	require.NotNil(t, got.Video, "update must persist replacing the video with an embed")
	assert.Equal(t, models.VideoKindEmbed, got.Video.Kind)
	assert.Equal(t, "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ", got.Video.URL)

	news.Video = nil
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Nil(t, got.Video, "update must persist clearing the video")
}

func TestNewsRepo_Video_ListAndListPublishedCarryVideo(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	fileNews := publishedNews("video-list-file", base)
	fileNews.Video = &models.Video{
		Kind: models.VideoKindFile,
		URL:  "https://example.com/videos/list-file.mp4",
	}
	embedNews := publishedNews("video-list-embed", base.Add(time.Hour))
	embedNews.Video = &models.Video{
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
	require.NotNil(t, listed[fileNews.Slug].Video, "List must carry the file video")
	assert.Equal(t, models.VideoKindFile, listed[fileNews.Slug].Video.Kind)
	assert.Equal(t, "https://example.com/videos/list-file.mp4", listed[fileNews.Slug].Video.URL)
	require.NotNil(t, listed[embedNews.Slug].Video, "List must carry the embed video")
	assert.Equal(t, models.VideoKindEmbed, listed[embedNews.Slug].Video.Kind)
	assert.Equal(t, "https://player.vimeo.com/video/123456789", listed[embedNews.Slug].Video.URL)
	assert.Nil(t, listed[plain.Slug].Video, "List must keep nil video nil")

	published, err := repo.ListPublished(ctx, models.ListFilter{Limit: 20})
	require.NoError(t, err)
	require.Len(t, published, 2, "drafts must not appear in the public list")
	publishedBySlug := bySlug(published)
	require.Contains(t, publishedBySlug, fileNews.Slug)
	require.Contains(t, publishedBySlug, embedNews.Slug)
	require.NotNil(t, publishedBySlug[fileNews.Slug].Video, "ListPublished must carry the file video")
	assert.Equal(t, models.VideoKindFile, publishedBySlug[fileNews.Slug].Video.Kind)
	assert.Equal(t, "https://example.com/videos/list-file.mp4", publishedBySlug[fileNews.Slug].Video.URL)
	require.NotNil(t, publishedBySlug[embedNews.Slug].Video, "ListPublished must carry the embed video")
	assert.Equal(t, models.VideoKindEmbed, publishedBySlug[embedNews.Slug].Video.Kind)
	assert.Equal(t, "https://player.vimeo.com/video/123456789", publishedBySlug[embedNews.Slug].Video.URL)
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
		assert.Nil(t, got.Video, "the rejected update must not change the video")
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
	news.ImageURLs = want
	require.NoError(t, repo.Create(ctx, news))

	bySlug, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, want, bySlug.ImageURLs, "Create/GetBySlug must round-trip image URLs in order")

	byID, err := repo.GetByID(ctx, news.ID)
	require.NoError(t, err)
	assert.Equal(t, want, byID.ImageURLs, "Create/GetByID must round-trip image URLs in order")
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
			news.ImageURLs = tt.images
			require.NoError(t, repo.Create(ctx, news))

			got, err := repo.GetBySlug(ctx, tt.slug)
			require.NoError(t, err)
			assert.Empty(t, got.ImageURLs, "no images must read back as empty")
			assert.Len(t, got.ImageURLs, 0, "no images must read back as a len-0 slice")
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
	news.ImageURLs = []string{first, second, third}
	require.NoError(t, repo.Create(ctx, news))

	news.ImageURLs = []string{third, first, second}
	require.NoError(t, repo.Update(ctx, news))
	got, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, []string{third, first, second}, got.ImageURLs,
		"update must persist the reordered image list")

	news.ImageURLs = []string{second}
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Equal(t, []string{second}, got.ImageURLs,
		"update must persist shrinking the image list to one")

	news.ImageURLs = nil
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Empty(t, got.ImageURLs, "update must persist clearing the image list")
	assert.Len(t, got.ImageURLs, 0)
}

func TestNewsRepo_ImageURLs_ListAndListPublishedCarryImageURLs(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	base := time.Date(2026, time.November, 23, 12, 0, 0, 0, time.UTC)

	withImages := publishedNews("images-list-with", base)
	withImages.ImageURLs = []string{
		"https://example.com/images/01.jpg",
		"https://example.com/images/02.jpg",
	}
	otherImages := publishedNews("images-list-other", base.Add(time.Hour))
	otherImages.ImageURLs = []string{"https://example.com/images/09.jpg"}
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
	assert.Equal(t, withImages.ImageURLs, listed[withImages.Slug].ImageURLs,
		"List must carry image URLs in order")
	assert.Equal(t, otherImages.ImageURLs, listed[otherImages.Slug].ImageURLs,
		"List must carry image URLs in order")
	assert.Empty(t, listed[plain.Slug].ImageURLs, "List must keep missing images empty")

	published, err := repo.ListPublished(ctx, models.ListFilter{Limit: 20})
	require.NoError(t, err)
	require.Len(t, published, 2, "drafts must not appear in the public list")
	publishedBySlug := bySlug(published)
	require.Contains(t, publishedBySlug, withImages.Slug)
	require.Contains(t, publishedBySlug, otherImages.Slug)
	assert.Equal(t, withImages.ImageURLs, publishedBySlug[withImages.Slug].ImageURLs,
		"ListPublished must carry image URLs in order")
	assert.Equal(t, otherImages.ImageURLs, publishedBySlug[otherImages.Slug].ImageURLs,
		"ListPublished must carry image URLs in order")
}

func TestNewsRepo_ImageURLs_CreateElevenRejectsMaxCheck(t *testing.T) {
	const constraint = "news_image_urls_max"

	repo := setupRepo(t)
	ctx := context.Background()

	news := draftNews("images-eleven-rejected")
	for i := 1; i <= 11; i++ {
		news.ImageURLs = append(news.ImageURLs, fmt.Sprintf("https://example.com/images/%02d.jpg", i))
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
	news.Video = &models.Video{
		Kind: models.VideoKindFile,
		URL:  "https://example.com/videos/article.mp4",
	}
	news.ImageURLs = images
	require.NoError(t, repo.Create(ctx, news))

	got, err := repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	require.NotNil(t, got.Video, "video must survive alongside images")
	assert.Equal(t, models.VideoKindFile, got.Video.Kind)
	assert.Equal(t, "https://example.com/videos/article.mp4", got.Video.URL)
	assert.Equal(t, images, got.ImageURLs, "images must survive alongside video")

	news.ImageURLs = []string{images[1]}
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	require.NotNil(t, got.Video, "updating images must keep the video")
	assert.Equal(t, models.VideoKindFile, got.Video.Kind)
	assert.Equal(t, "https://example.com/videos/article.mp4", got.Video.URL)
	assert.Equal(t, []string{images[1]}, got.ImageURLs)

	news.Video = nil
	require.NoError(t, repo.Update(ctx, news))
	got, err = repo.GetBySlug(ctx, news.Slug)
	require.NoError(t, err)
	assert.Nil(t, got.Video, "clearing the video must be possible with images present")
	assert.Equal(t, []string{images[1]}, got.ImageURLs,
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

// --- Image archive: stored covers and photos with their article ---

const archiveBase = "https://cdn.example.com/"

// archiveArticle builds a draft with a cover and photos, created at createdAt.
func archiveArticle(slug string, createdAt time.Time, cover string, images ...[3]string) *models.News {
	news := draftNews(slug)
	news.Title = "Новина " + slug
	news.CreatedAt, news.UpdatedAt = createdAt, createdAt
	news.CoverURL = cover
	news.CoverCaption = "Обкладинка " + slug
	news.CoverAuthor = "Фотограф " + slug
	for _, image := range images {
		news.ImageURLs = append(news.ImageURLs, image[0])
		news.ImageCaptions = append(news.ImageCaptions, image[1])
		news.ImageAuthors = append(news.ImageAuthors, image[2])
	}

	return news
}

func archiveURLs(images []*models.ArchiveImage) []string {
	urls := make([]string, 0, len(images))
	for _, image := range images {
		urls = append(urls, image.URL)
	}

	return urls
}

func TestNewsRepo_ListArchiveImages(t *testing.T) {
	repo := setupRepo(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	require.NoError(t, repo.Create(ctx, archiveArticle("stara", now.Add(-time.Hour), archiveBase+"covers/stara.webp")))
	require.NoError(t, repo.Create(ctx, archiveArticle("nova", now, archiveBase+"covers/nova.webp",
		[3]string{archiveBase + "images/nova-1.webp", "Кіт на даху", "Олена"},
		[3]string{"https://elsewhere.example/photo.jpg", "Чуже", ""},
		[3]string{archiveBase + "images/nova-2.webp", "", ""},
	)))
	require.NoError(t, repo.Create(ctx, archiveArticle("bez-oblozhky", now.Add(-2*time.Hour), "")))

	t.Run("newest article first, cover before photos, only storage URLs", func(t *testing.T) {
		images, err := repo.ListArchiveImages(ctx, []string{archiveBase}, "", 10, 0)

		require.NoError(t, err)
		assert.Equal(t, []string{
			archiveBase + "covers/nova.webp",
			archiveBase + "images/nova-1.webp",
			archiveBase + "images/nova-2.webp",
			archiveBase + "covers/stara.webp",
		}, archiveURLs(images))
		assert.Equal(t, models.ArchiveKindCover, images[0].Kind)
		assert.Equal(t, "Обкладинка nova", images[0].Caption)
		assert.Equal(t, "Фотограф nova", images[0].Author)
		assert.Equal(t, models.ArchiveKindImage, images[1].Kind)
		assert.Equal(t, "Кіт на даху", images[1].Caption)
		assert.Equal(t, "Олена", images[1].Author)
		assert.Equal(t, "nova", images[1].NewsSlug)
		assert.Equal(t, "Новина nova", images[1].NewsTitle)
		assert.True(t, now.Equal(images[1].NewsCreatedAt), "got %v", images[1].NewsCreatedAt)
	})

	t.Run("pages", func(t *testing.T) {
		images, err := repo.ListArchiveImages(ctx, []string{archiveBase}, "", 2, 2)

		require.NoError(t, err)
		assert.Equal(t, []string{archiveBase + "images/nova-2.webp", archiveBase + "covers/stara.webp"}, archiveURLs(images))
	})

	t.Run("search by caption, author and title, case-insensitive", func(t *testing.T) {
		for query, want := range map[string][]string{
			"кІт":          {archiveBase + "images/nova-1.webp"},
			"олена":        {archiveBase + "images/nova-1.webp"},
			"новина stara": {archiveBase + "covers/stara.webp"},
			"100%":         {},
		} {
			images, err := repo.ListArchiveImages(ctx, []string{archiveBase}, query, 10, 0)

			require.NoError(t, err, query)
			assert.Equal(t, want, archiveURLs(images), query)
		}
	})
}
