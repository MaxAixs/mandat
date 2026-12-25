package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
)

// ArchiveRepo reads the image archive and saves and deletes its own photos.
type ArchiveRepo struct {
	pool *pgxpool.Pool
}

// NewArchiveRepo creates an ArchiveRepo over pool.
func NewArchiveRepo(pool *pgxpool.Pool) *ArchiveRepo {
	return &ArchiveRepo{pool: pool}
}

// ListArchiveImages lists the stored covers, article photos and archive uploads whose URL starts with
// one of urlPrefixes and whose article title, caption or author contains query (case-insensitive;
// empty matches all): newest article or upload first, a cover before its article's photos.
func (r *ArchiveRepo) ListArchiveImages(
	ctx context.Context,
	urlPrefixes []string,
	query string,
	limit int,
	offset int,
) ([]*models.ArchiveImage, error) {
	const fc = "archiveRepo_ListArchiveImages"

	rows, err := r.pool.Query(ctx, `WITH photos AS (
		SELECT n.id, n.slug, n.title, n.created_at, 0::bigint AS position, 'cover' AS kind,
			n.cover_url AS url, n.cover_caption AS caption, n.cover_author AS author
		FROM news n
		UNION ALL
		SELECT n.id, n.slug, n.title, n.created_at, p.position, 'image',
			p.url, COALESCE(p.caption, ''), COALESCE(p.author, '')
		FROM news n,
			unnest(n.image_urls, n.image_captions, n.image_authors) WITH ORDINALITY AS p(url, caption, author, position)
		UNION ALL
		SELECT a.id, '', '', a.created_at, 0, 'upload', a.url, a.caption, a.author
		FROM archive_images a
	)
	SELECT url, kind, caption, author, slug, title, created_at FROM photos
	WHERE EXISTS (SELECT 1 FROM unnest($1::text[]) AS prefix WHERE starts_with(url, prefix)) AND ($2 = ''
		OR title ILIKE '%' || $3 || '%' ESCAPE '\'
		OR caption ILIKE '%' || $3 || '%' ESCAPE '\'
		OR author ILIKE '%' || $3 || '%' ESCAPE '\')
	ORDER BY created_at DESC, id, position
	LIMIT $4 OFFSET $5`,
		urlPrefixes, query, escapeLike(query), limit, offset,
	)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	images, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*models.ArchiveImage, error) {
		var image models.ArchiveImage
		err := row.Scan(&image.URL, &image.Kind, &image.Caption, &image.Author,
			&image.NewsSlug, &image.NewsTitle, &image.NewsCreatedAt)

		return &image, err
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return images, nil
}

// AddArchiveImage saves a photo added to the archive itself and fills the time it was added.
func (r *ArchiveRepo) AddArchiveImage(ctx context.Context, image *models.ArchiveImage) error {
	const fc = "archiveRepo_AddArchiveImage"

	err := r.pool.QueryRow(ctx, `INSERT INTO archive_images (url, caption, author) VALUES ($1, $2, $3)
		RETURNING created_at`, image.URL, image.Caption, image.Author).Scan(&image.NewsCreatedAt)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}

	return nil
}

// DeleteArchiveImage removes the archive upload stored at url; article covers and photos are
// not archive uploads.
func (r *ArchiveRepo) DeleteArchiveImage(ctx context.Context, url string) error {
	const fc = "archiveRepo_DeleteArchiveImage"

	tag, err := r.pool.Exec(ctx, `DELETE FROM archive_images WHERE url = $1`, url)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%s: %w", fc, errs.ErrArchiveImageNotFound)
	}

	return nil
}
