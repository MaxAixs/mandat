package postgres

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/richtext"
)

// queuedJobGuard limits a queue write to the claimed row while it is still automatic,
// pending and made for the same original ($1 news, $2 lang, $3 source hash).
const queuedJobGuard = ` FROM news n
	WHERE t.news_id = $1 AND t.lang = $2 AND n.id = t.news_id
	AND NOT t.manual AND t.status = 'pending' AND ` + sourceHashSQL + ` = $3`

// TranslationRepo persists article translations and their background queue.
type TranslationRepo struct {
	pool *pgxpool.Pool
}

// NewTranslationRepo creates a TranslationRepo backed by pool.
func NewTranslationRepo(pool *pgxpool.Pool) *TranslationRepo {
	return &TranslationRepo{pool: pool}
}

// ListTranslations returns the translations of the given articles, keyed by article and language.
// Articles without rows are absent from the map.
func (r *TranslationRepo) ListTranslations(ctx context.Context,
	newsIDs []uuid.UUID,
) (map[uuid.UUID]map[models.Lang]*models.Translation, error) {
	const fc = "translationRepo_ListTranslations"

	rows, err := r.pool.Query(ctx, `SELECT news_id, lang, title, tab_title, description, text, meta_description,
		tags, cover_caption, image_captions, text_format, video_caption, status, manual, error, updated_at
		FROM news_translations WHERE news_id = ANY($1)`, newsIDs)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	defer rows.Close()

	result := map[uuid.UUID]map[models.Lang]*models.Translation{}
	for rows.Next() {
		var (
			newsID      uuid.UUID
			translation models.Translation
			format      models.TextFormat
		)
		err := rows.Scan(&newsID, &translation.Lang, &translation.Title, &translation.TabTitle, &translation.Description,
			&translation.Text, &translation.MetaDescription, &translation.Tags, &translation.CoverCaption,
			&translation.ImageCaptions, &format, &translation.VideoCaption, &translation.Status, &translation.Manual,
			&translation.Error, &translation.UpdatedAt)
		if err != nil {
			return nil, fmt.Errorf("%s: scan: %w", fc, err)
		}
		translation.Text = richtext.Normalize(translation.Text, format)
		if result[newsID] == nil {
			result[newsID] = map[models.Lang]*models.Translation{}
		}
		result[newsID][translation.Lang] = &translation
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: rows: %w", fc, err)
	}

	return result, nil
}

// SaveTranslation stores a hand-edited translation: done, manual, made from the current original.
// errs.ErrNewsNotFound when the article does not exist.
func (r *TranslationRepo) SaveTranslation(
	ctx context.Context,
	newsID uuid.UUID,
	lang models.Lang,
	text models.TranslationText,
) error {
	const fc = "translationRepo_SaveTranslation"

	tag, err := r.pool.Exec(ctx, `INSERT INTO news_translations AS t
		(news_id, lang, title, tab_title, description, text, meta_description, tags, cover_caption, image_captions,
		text_format, video_caption, status, manual, source_hash)
		SELECT n.id, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'html', $11, 'done', TRUE, `+sourceHashSQL+` FROM news n WHERE n.id = $1
		ON CONFLICT (news_id, lang) DO UPDATE SET title = EXCLUDED.title,
			tab_title = EXCLUDED.tab_title,
			description = EXCLUDED.description, text = EXCLUDED.text,
			meta_description = EXCLUDED.meta_description, tags = EXCLUDED.tags,
			cover_caption = EXCLUDED.cover_caption, image_captions = EXCLUDED.image_captions,
			text_format = EXCLUDED.text_format, video_caption = EXCLUDED.video_caption,
			status = 'done', manual = TRUE,
			source_hash = EXCLUDED.source_hash, attempts = 0, error = '', updated_at = now()`,
		newsID, lang, text.Title, text.TabTitle, text.Description, text.Text, text.MetaDescription, textArray(text.Tags),
		text.CoverCaption, textArray(text.ImageCaptions), text.VideoCaption)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%s: %w", fc, errs.ErrNewsNotFound)
	}

	return nil
}

// Retranslate queues a translation again: pending, not manual, no attempts, due now.
// errs.ErrNewsNotFound when the article does not exist.
func (r *TranslationRepo) Retranslate(ctx context.Context, newsID uuid.UUID, lang models.Lang) error {
	const fc = "translationRepo_Retranslate"

	tag, err := r.pool.Exec(ctx, `INSERT INTO news_translations AS t (news_id, lang, status, source_hash)
		SELECT n.id, $2, 'pending', `+sourceHashSQL+` FROM news n WHERE n.id = $1
		ON CONFLICT (news_id, lang) DO UPDATE SET status = 'pending', manual = FALSE, attempts = 0,
			next_try_at = now(), error = '', source_hash = EXCLUDED.source_hash, updated_at = now()`,
		newsID, lang)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%s: %w", fc, errs.ErrNewsNotFound)
	}

	return nil
}

// ClaimTranslations takes up to limit due pending translations, oldest due first, skipping
// rows locked by another worker; claimed rows are not due again until lease passes.
func (r *TranslationRepo) ClaimTranslations(
	ctx context.Context,
	limit int,
	lease time.Duration,
) ([]*models.TranslationJob, error) {
	const fc = "translationRepo_ClaimTranslations"

	rows, err := r.pool.Query(ctx, `WITH due AS (
			SELECT news_id, lang, next_try_at FROM news_translations
			WHERE status = 'pending' AND next_try_at <= now()
			ORDER BY next_try_at, news_id, lang
			LIMIT $1
			FOR UPDATE SKIP LOCKED
		)
		UPDATE news_translations t SET next_try_at = now() + make_interval(secs => $2)
		FROM due, news n
		WHERE t.news_id = due.news_id AND t.lang = due.lang AND n.id = t.news_id
		RETURNING t.news_id, n.language, t.lang, n.title, n.tab_title, n.description, n.text, n.meta_description,
			n.tags, n.cover_caption, n.image_captions, n.text_format, n.video_caption, `+sourceHashSQL+`, t.attempts, due.next_try_at`,
		limit, lease.Seconds())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	type claimed struct {
		job *models.TranslationJob
		due time.Time
	}

	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (claimed, error) {
		var (
			item   claimed
			format models.TextFormat
		)
		job := &models.TranslationJob{}
		err := row.Scan(&job.NewsID, &job.From, &job.To, &job.Source.Title, &job.Source.TabTitle, &job.Source.Description,
			&job.Source.Text, &job.Source.MetaDescription, &job.Source.Tags, &job.Source.CoverCaption,
			&job.Source.ImageCaptions, &format, &job.Source.VideoCaption, &job.SourceHash, &job.Attempts, &item.due)
		job.Source.Text = richtext.StripMarkers(richtext.Normalize(job.Source.Text, format))
		item.job = job

		return item, err
	})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	// RETURNING has no order: restore oldest due first.
	slices.SortStableFunc(items, func(a, b claimed) int { return a.due.Compare(b.due) })
	jobs := make([]*models.TranslationJob, 0, len(items))
	for _, item := range items {
		jobs = append(jobs, item.job)
	}

	return jobs, nil
}

// CompleteTranslation stores a finished translation unless the original changed since the
// claim or the row became manual; it reports whether the text was stored.
func (r *TranslationRepo) CompleteTranslation(
	ctx context.Context,
	job *models.TranslationJob,
	text models.TranslationText,
) (bool, error) {
	const fc = "translationRepo_CompleteTranslation"

	tag, err := r.pool.Exec(ctx, `UPDATE news_translations t SET title = $4, tab_title = $5, description = $6,
		text = $7, meta_description = $8, tags = $9, cover_caption = $10, image_captions = $11,
		text_format = 'html', video_caption = $12,
		status = 'done', attempts = 0, error = '', source_hash = $3, updated_at = now()`+queuedJobGuard,
		job.NewsID, job.To, job.SourceHash, text.Title, text.TabTitle, text.Description, text.Text, text.MetaDescription,
		textArray(text.Tags), text.CoverCaption, textArray(text.ImageCaptions), text.VideoCaption)
	if err != nil {
		return false, fmt.Errorf("%s: %w", fc, err)
	}

	return tag.RowsAffected() > 0, nil
}

// RetryTranslation records a failed try and makes the row due again at nextTryAt.
// It does nothing when the original changed since the claim.
func (r *TranslationRepo) RetryTranslation(
	ctx context.Context,
	job *models.TranslationJob,
	nextTryAt time.Time,
	reason string,
) error {
	const fc = "translationRepo_RetryTranslation"

	_, err := r.pool.Exec(ctx, `UPDATE news_translations t SET attempts = t.attempts + 1,
		next_try_at = $4, error = $5, updated_at = now()`+queuedJobGuard,
		job.NewsID, job.To, job.SourceHash, nextTryAt, reason)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}

	return nil
}

// FailTranslation gives the row up as failed with reason for the admin panel.
// It does nothing when the original changed since the claim.
func (r *TranslationRepo) FailTranslation(ctx context.Context, job *models.TranslationJob, reason string) error {
	const fc = "translationRepo_FailTranslation"

	_, err := r.pool.Exec(ctx, `UPDATE news_translations t SET status = 'failed',
		attempts = t.attempts + 1, error = $4, updated_at = now()`+queuedJobGuard,
		job.NewsID, job.To, job.SourceHash, reason)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}

	return nil
}
