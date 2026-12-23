package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
)

// MediaFileRepo keeps photos in PostgreSQL while the cloud storage is unavailable.
type MediaFileRepo struct {
	pool *pgxpool.Pool
}

// NewMediaFileRepo creates a MediaFileRepo backed by pool.
func NewMediaFileRepo(pool *pgxpool.Pool) *MediaFileRepo {
	return &MediaFileRepo{pool: pool}
}

// Save stores a new file; a taken key is errs.ErrConflict.
func (r *MediaFileRepo) Save(ctx context.Context, file models.MediaFile) error {
	const fc = "mediaFileRepo_Save"

	_, err := r.pool.Exec(ctx, `INSERT INTO media_files (key, content_type, data) VALUES ($1, $2, $3)`,
		file.Key, file.ContentType, file.Data,
	)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, mapError(err, errs.ErrObjectNotFound))
	}

	return nil
}

// Get returns the file at key; a missing one is errs.ErrObjectNotFound.
func (r *MediaFileRepo) Get(ctx context.Context, key string) (*models.MediaFile, error) {
	const fc = "mediaFileRepo_Get"

	var file models.MediaFile
	err := r.pool.QueryRow(ctx, `SELECT key, content_type, data FROM media_files WHERE key = $1`, key).
		Scan(&file.Key, &file.ContentType, &file.Data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, mapError(err, errs.ErrObjectNotFound))
	}

	return &file, nil
}

// Delete removes the file at key and reports whether there was one.
func (r *MediaFileRepo) Delete(ctx context.Context, key string) (bool, error) {
	const fc = "mediaFileRepo_Delete"

	tag, err := r.pool.Exec(ctx, `DELETE FROM media_files WHERE key = $1`, key)
	if err != nil {
		return false, fmt.Errorf("%s: %w", fc, err)
	}

	return tag.RowsAffected() > 0, nil
}

// ListStored returns the keys of at most limit files that articles and cards own, oldest first.
func (r *MediaFileRepo) ListStored(ctx context.Context, limit int) ([]string, error) {
	const fc = "mediaFileRepo_ListStored"

	rows, err := r.pool.Query(ctx, `SELECT key FROM media_files
		WHERE NOT starts_with(key, 'pending/') ORDER BY created_at, key LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return keys, nil
}

// DeletePending removes the uploads no article claimed that were made before the given time.
func (r *MediaFileRepo) DeletePending(ctx context.Context, before time.Time) (int64, error) {
	const fc = "mediaFileRepo_DeletePending"

	tag, err := r.pool.Exec(ctx,
		`DELETE FROM media_files WHERE starts_with(key, 'pending/') AND created_at < $1`, before)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", fc, err)
	}

	return tag.RowsAffected(), nil
}

// QueueDeletion remembers that the cloud has to remove key; a queued key stays queued.
func (r *MediaFileRepo) QueueDeletion(ctx context.Context, key string) error {
	const fc = "mediaFileRepo_QueueDeletion"

	_, err := r.pool.Exec(ctx, `INSERT INTO media_deletions (key) VALUES ($1) ON CONFLICT (key) DO NOTHING`, key)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}

	return nil
}

// DeletionQueued reports that key still has to be removed from the cloud.
func (r *MediaFileRepo) DeletionQueued(ctx context.Context, key string) (bool, error) {
	const fc = "mediaFileRepo_DeletionQueued"

	var queued bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM media_deletions WHERE key = $1)`, key).Scan(&queued)
	if err != nil {
		return false, fmt.Errorf("%s: %w", fc, err)
	}

	return queued, nil
}

// ListDeletions returns at most limit queued keys, oldest first.
func (r *MediaFileRepo) ListDeletions(ctx context.Context, limit int) ([]string, error) {
	const fc = "mediaFileRepo_ListDeletions"

	rows, err := r.pool.Query(ctx, `SELECT key FROM media_deletions ORDER BY created_at, key LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return keys, nil
}

// FinishDeletion forgets a queued key once the cloud has removed it.
func (r *MediaFileRepo) FinishDeletion(ctx context.Context, key string) error {
	const fc = "mediaFileRepo_FinishDeletion"

	if _, err := r.pool.Exec(ctx, `DELETE FROM media_deletions WHERE key = $1`, key); err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}

	return nil
}
