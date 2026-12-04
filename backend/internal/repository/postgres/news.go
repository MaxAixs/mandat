// Package postgres implements the news repository over PostgreSQL.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
)

// newsColumns is the canonical column list shared by SELECT queries.
const newsColumns = `id, slug, category, title, description, text, language,
	status, views, main_event, hero, image_url, source, source_url, video_kind, video_url,
	image_urls, published_at, created_at, updated_at`

// heroPickCTE selects the hero article ($1 is the published status): the assigned
// hero, else the newest category main event.
const heroPickCTE = `hero_pick AS (
	SELECT id FROM news
	WHERE status = $1 AND (hero OR main_event)
	ORDER BY hero DESC, published_at DESC NULLS LAST, id DESC
	LIMIT 1
)`

// commandExecutor is the Exec surface shared by the pool and transactions.
type commandExecutor interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// scanner abstracts QueryRow and Rows for shared scanning logic.
type scanner interface {
	Scan(dest ...any) error
}

// NewsRepo persists news articles in PostgreSQL.
type NewsRepo struct {
	pool *pgxpool.Pool
}

// NewNewsRepo creates a NewsRepo backed by pool.
func NewNewsRepo(pool *pgxpool.Pool) *NewsRepo {
	return &NewsRepo{pool: pool}
}

// Create inserts a news article with caller-assigned ID and timestamps.
func (r *NewsRepo) Create(ctx context.Context, news *models.News) error {
	const fc = "newsRepo_Create"

	var err error
	selectsFlags := news.MainEvent || news.Hero
	if news.Status == models.StatusPublished && selectsFlags {
		err = r.withPublishedFlagsLock(ctx, news, func(tx pgx.Tx) error {
			return insertNews(ctx, tx, news)
		})
	} else {
		err = insertNews(ctx, r.pool, news)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", fc, mapError(err, errs.ErrNewsNotFound))
	}

	return nil
}

// GetBySlug returns one article or errs.ErrNewsNotFound.
func (r *NewsRepo) GetBySlug(ctx context.Context, slug string) (*models.News, error) {
	const fc = "newsRepo_GetBySlug"

	query := `SELECT ` + newsColumns + ` FROM news WHERE slug = $1`

	news, err := scanNews(r.pool.QueryRow(ctx, query, slug))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, mapError(err, errs.ErrNewsNotFound))
	}

	return news, nil
}

// GetByID returns one article or errs.ErrNewsNotFound.
func (r *NewsRepo) GetByID(ctx context.Context, id uuid.UUID) (*models.News, error) {
	const fc = "newsRepo_GetByID"

	query := `SELECT ` + newsColumns + ` FROM news WHERE id = $1`

	news, err := scanNews(r.pool.QueryRow(ctx, query, id))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, mapError(err, errs.ErrNewsNotFound))
	}

	return news, nil
}

// List returns a page of articles (newest first).
func (r *NewsRepo) List(ctx context.Context, filter models.ListFilter) ([]*models.News, error) {
	const fc = "newsRepo_List"

	listQuery := `SELECT ` + newsColumns + ` FROM news`

	var (
		args       []any
		conditions []string
	)
	if filter.Status != nil {
		args = append(args, *filter.Status)
		conditions = append(conditions, fmt.Sprintf(`status = $%d`, len(args)))
	}
	if filter.Category != nil {
		args = append(args, *filter.Category)
		conditions = append(conditions, fmt.Sprintf(`category = $%d`, len(args)))
	}
	if len(conditions) > 0 {
		listQuery += ` WHERE ` + strings.Join(conditions, ` AND `)
	}

	limitPos := len(args) + 1
	offsetPos := len(args) + 2
	listQuery += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d`, limitPos, offsetPos)
	args = append(args, filter.Limit, filter.Offset)

	rows, err := r.pool.Query(ctx, listQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, mapError(err, errs.ErrNewsNotFound))
	}

	items, err := collectNews(rows)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return items, nil
}

// ListPublished returns a page of published articles, newest publication first.
// A category page puts its main event first.
func (r *NewsRepo) ListPublished(ctx context.Context, filter models.ListFilter) ([]*models.News, error) {
	const fc = "newsRepo_ListPublished"

	query := `SELECT ` + newsColumns + ` FROM news WHERE status = $1`
	args := []any{models.StatusPublished}
	order := ` ORDER BY published_at DESC NULLS LAST, id DESC`
	if filter.Category != nil {
		args = append(args, *filter.Category)
		query += fmt.Sprintf(` AND category = $%d`, len(args))
		order = ` ORDER BY main_event DESC, published_at DESC NULLS LAST, id DESC`
	}

	query += order + fmt.Sprintf(` LIMIT $%d OFFSET $%d`, len(args)+1, len(args)+2)
	args = append(args, filter.Limit, filter.Offset)

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, mapError(err, errs.ErrNewsNotFound))
	}

	items, err := collectNews(rows)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return items, nil
}

// ListHomeFeed returns a page of the home-page cards: published articles without
// the hero pick, the newest other category main event first, then newest first.
func (r *NewsRepo) ListHomeFeed(ctx context.Context, filter models.ListFilter) ([]*models.News, error) {
	const fc = "newsRepo_ListHomeFeed"

	query := `WITH ` + heroPickCTE + `,
		lead_pick AS (
			SELECT id FROM news
			WHERE status = $1 AND main_event AND id NOT IN (SELECT id FROM hero_pick)
			ORDER BY published_at DESC NULLS LAST, id DESC
			LIMIT 1
		)
		SELECT ` + newsColumns + ` FROM news
		WHERE status = $1 AND id NOT IN (SELECT id FROM hero_pick)
		ORDER BY id IN (SELECT id FROM lead_pick) DESC, published_at DESC NULLS LAST, id DESC
		LIMIT $2 OFFSET $3`

	rows, err := r.pool.Query(ctx, query, models.StatusPublished, filter.Limit, filter.Offset)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, mapError(err, errs.ErrNewsNotFound))
	}

	items, err := collectNews(rows)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return items, nil
}

// GetHero returns the article for the home-page hero: the assigned hero, else the
// newest category main event; errs.ErrNewsNotFound when there is neither.
func (r *NewsRepo) GetHero(ctx context.Context) (*models.News, error) {
	const fc = "newsRepo_GetHero"

	query := `WITH ` + heroPickCTE + `
		SELECT ` + newsColumns + ` FROM news WHERE id IN (SELECT id FROM hero_pick)`

	news, err := scanNews(r.pool.QueryRow(ctx, query, models.StatusPublished))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, mapError(err, errs.ErrNewsNotFound))
	}

	return news, nil
}

// SearchPublished returns up to limit published articles whose title contains query.
// Title matching relies on ILIKE case folding, which follows the database
// collation: the database must use a UTF-8 collation for Cyrillic search
// to stay case-insensitive.
func (r *NewsRepo) SearchPublished(ctx context.Context, query string, limit int) ([]*models.News, error) {
	const fc = "newsRepo_SearchPublished"

	rows, err := r.pool.Query(
		ctx,
		`SELECT `+newsColumns+` FROM news
		WHERE status = $1 AND title ILIKE '%' || $2 || '%' ESCAPE '\'
		ORDER BY published_at DESC NULLS LAST, id DESC LIMIT $3`,
		models.StatusPublished,
		escapeLike(query),
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, mapError(err, errs.ErrNewsNotFound))
	}

	items, err := collectNews(rows)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return items, nil
}

// Update overwrites all editable fields of the article with news.ID.
func (r *NewsRepo) Update(ctx context.Context, news *models.News) error {
	const fc = "newsRepo_Update"

	var err error
	selectsFlags := news.MainEvent || news.Hero
	if news.Status == models.StatusPublished && selectsFlags {
		err = r.withPublishedFlagsLock(ctx, news, func(tx pgx.Tx) error {
			return updateNews(ctx, tx, news)
		})
	} else {
		err = updateNews(ctx, r.pool, news)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", fc, mapError(err, errs.ErrNewsNotFound))
	}

	return nil
}

// withPublishedFlagsLock writes a published article that takes a unique flag
// (category main event, site hero), clearing the previous holder first.
func (r *NewsRepo) withPublishedFlagsLock(
	ctx context.Context,
	news *models.News,
	write func(pgx.Tx) error,
) (err error) {
	const fc = "newsRepo_withPublishedFlagsLock"

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("%s: begin: %w", fc, err)
	}
	defer func() {
		rollbackErr := tx.Rollback(ctx)
		if rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			err = errors.Join(err, fmt.Errorf("%s: rollback: %w", fc, rollbackErr))
		}
	}()

	if _, err = tx.Exec(ctx, `LOCK TABLE news IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return fmt.Errorf("%s: lock: %w", fc, err)
	}
	if news.MainEvent {
		if _, err = tx.Exec(ctx, `UPDATE news SET main_event = FALSE
			WHERE status = 'published' AND main_event = TRUE AND category = $1`, news.Category); err != nil {
			return fmt.Errorf("%s: clear main event: %w", fc, err)
		}
	}
	if news.Hero {
		if _, err = tx.Exec(ctx, `UPDATE news SET hero = FALSE
			WHERE status = 'published' AND hero = TRUE`); err != nil {
			return fmt.Errorf("%s: clear hero: %w", fc, err)
		}
	}
	if err = write(tx); err != nil {
		return fmt.Errorf("%s: write: %w", fc, err)
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("%s: commit: %w", fc, err)
	}

	return nil
}

// Delete removes the article with the given id (hard delete).
func (r *NewsRepo) Delete(ctx context.Context, id uuid.UUID) error {
	const fc = "newsRepo_Delete"

	tag, err := r.pool.Exec(ctx, `DELETE FROM news WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%s: %w", fc, errs.ErrNewsNotFound)
	}

	return nil
}

func insertNews(ctx context.Context, db commandExecutor, news *models.News) error {
	const fc = "newsRepo_insertNews"

	query := `INSERT INTO news
		(id, slug, category, title, description, text, language, status,
		main_event, hero, image_url, source, source_url, video_kind, video_url,
		image_urls, published_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)`

	videoKind, videoURL := videoValues(news.Video)
	_, err := db.Exec(ctx, query,
		news.ID, news.Slug, news.Category, news.Title, news.Description,
		news.Text, news.Language, news.Status, news.MainEvent, news.Hero,
		news.ImageURL, news.Source, news.SourceURL, videoKind, videoURL,
		imageValues(news.ImageURLs), news.PublishedAt, news.CreatedAt, news.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}

	return nil
}

func scanNews(row scanner) (*models.News, error) {
	var (
		news      models.News
		videoKind *string
		videoURL  string
	)

	err := row.Scan(
		&news.ID, &news.Slug, &news.Category, &news.Title, &news.Description,
		&news.Text, &news.Language, &news.Status, &news.Views,
		&news.MainEvent, &news.Hero, &news.ImageURL, &news.Source, &news.SourceURL, &videoKind, &videoURL,
		&news.ImageURLs, &news.PublishedAt, &news.CreatedAt, &news.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	if videoKind != nil {
		news.Video = &models.Video{Kind: models.VideoKind(*videoKind), URL: videoURL}
	}

	return &news, nil
}

// collectNews scans every row into an article and closes rows.
func collectNews(rows pgx.Rows) ([]*models.News, error) {
	defer rows.Close()

	var items []*models.News
	for rows.Next() {
		news, err := scanNews(rows)
		if err != nil {
			return nil, fmt.Errorf("scan: %w", err)
		}
		items = append(items, news)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows: %w", err)
	}

	return items, nil
}

// escapeLike escapes the LIKE pattern metacharacters in s.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func updateNews(ctx context.Context, db commandExecutor, news *models.News) error {
	const fc = "newsRepo_updateNews"

	query := `UPDATE news SET
		slug = $2, category = $3, title = $4, description = $5, text = $6,
		language = $7, status = $8, main_event = $9, hero = $10, image_url = $11,
		source = $12, source_url = $13, video_kind = $14, video_url = $15,
		image_urls = $16, published_at = $17, updated_at = $18
		WHERE id = $1`

	videoKind, videoURL := videoValues(news.Video)
	tag, err := db.Exec(ctx, query,
		news.ID, news.Slug, news.Category, news.Title, news.Description, news.Text,
		news.Language, news.Status, news.MainEvent, news.Hero, news.ImageURL,
		news.Source, news.SourceURL, videoKind, videoURL, imageValues(news.ImageURLs),
		news.PublishedAt, news.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%s: %w", fc, errs.ErrNewsNotFound)
	}

	return nil
}

// videoValues maps an optional video onto its nullable kind and URL columns.
func videoValues(video *models.Video) (*string, string) {
	if video == nil {
		return nil, ""
	}
	kind := string(video.Kind)

	return &kind, video.URL
}

// imageValues maps the image list onto the NOT NULL array column; nil becomes empty.
func imageValues(urls []string) []string {
	if urls == nil {
		return []string{}
	}

	return urls
}
