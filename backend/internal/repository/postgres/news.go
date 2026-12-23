// Package postgres implements the news repository over PostgreSQL.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/richtext"
)

// newsColumns is the canonical column list shared by SELECT queries.
const newsColumns = `id, slug, category, title, tab_title, description, text, language,
	status, views, main_event, hero, cover_url, source, source_url, video_kind, video_url,
	image_urls, publish_at, published_at, created_at, updated_at,
	meta_description, tags, cover_caption, cover_author, image_captions, image_authors,
	text_format, video_caption, ''`

// localizedColumns mirror newsColumns for `news n` joined with its done translation `t`:
// the translated texts when there is one, else the original; language is the texts' language.
// Translated image captions are used only while they still match the article's images one to
// one; photo authors are never translated. The last column is the original text whose photo
// markers a translation takes over, empty when there are none.
const localizedColumns = `n.id, n.slug, n.category, COALESCE(t.title, n.title),
	COALESCE(t.tab_title, n.tab_title),
	COALESCE(t.description, n.description), COALESCE(t.text, n.text), COALESCE(t.lang, n.language),
	n.status, n.views, n.main_event, n.hero, n.cover_url, n.source, n.source_url, n.video_kind,
	n.video_url, n.image_urls, n.publish_at, n.published_at, n.created_at, n.updated_at,
	COALESCE(t.meta_description, n.meta_description), COALESCE(t.tags, n.tags),
	COALESCE(t.cover_caption, n.cover_caption), n.cover_author,
	CASE WHEN cardinality(t.image_captions) = cardinality(n.image_captions)
		THEN t.image_captions ELSE n.image_captions END,
	n.image_authors, COALESCE(t.text_format, n.text_format), COALESCE(t.video_caption, n.video_caption),
	CASE WHEN t.text IS NOT NULL AND n.text_format = 'html' AND n.text LIKE '%<figure data-%' THEN n.text ELSE '' END`

// localizedFrom joins the done translation in the language bound to the given placeholder.
const localizedFrom = ` FROM news n LEFT JOIN news_translations t
	ON t.news_id = n.id AND t.lang = $%d AND t.status = 'done'`

// sourceHashSQL identifies the original an automatic translation is made from: every
// translated field, array elements joined by chr(30). The text is hashed as stored but without
// its media markers, which are not translated, and an empty video caption adds nothing, so rows
// hashed before those existed keep their hash.
const sourceHashSQL = `md5(n.language || chr(31) || n.title || chr(31) || n.tab_title || chr(31) || n.description ||
	chr(31) || regexp_replace(n.text, '<figure data-(photo="[0-9]+"|telegram="[A-Za-z0-9_]+/[0-9]+")></figure>', '', 'g') ||
	chr(31) || n.meta_description || chr(31) || array_to_string(n.tags, chr(30)) ||
	chr(31) || n.cover_caption || chr(31) || array_to_string(n.image_captions, chr(30)) ||
	CASE WHEN n.video_caption <> '' THEN chr(31) || n.video_caption ELSE '' END)`

// slugTargetSQL resolves $1 to an article id: the current slug first, else an old one.
const slugTargetSQL = `COALESCE((SELECT id FROM news WHERE slug = $1),
	(SELECT news_id FROM news_slug_history WHERE slug = $1))`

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

// Create inserts a news article with caller-assigned ID and timestamps, together with a
// pending translation row for every non-original language.
func (r *NewsRepo) Create(ctx context.Context, news *models.News) error {
	const fc = "newsRepo_Create"

	err := r.inTx(ctx, news, func(tx pgx.Tx) error {
		if err := claimSlug(ctx, tx, news); err != nil {
			return err
		}
		if err := insertNews(ctx, tx, news); err != nil {
			return err
		}

		return syncTranslations(ctx, tx, news.ID)
	})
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

// GetLocalizedBySlug returns one article with its texts in lang: the done translation, else
// the original; Language reports the language of the returned texts. errs.ErrNewsNotFound
// when there is no such article.
func (r *NewsRepo) GetLocalizedBySlug(ctx context.Context, slug string, lang models.Lang) (*models.News, error) {
	const fc = "newsRepo_GetLocalizedBySlug"

	query := `SELECT ` + localizedColumns + fmt.Sprintf(localizedFrom, 2) + ` WHERE n.id = ` + slugTargetSQL

	news, err := scanNews(r.pool.QueryRow(ctx, query, slug, lang))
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
// A category page puts its main event first. Texts follow filter.Lang (see GetLocalizedBySlug).
func (r *NewsRepo) ListPublished(ctx context.Context, filter models.ListFilter) ([]*models.News, error) {
	const fc = "newsRepo_ListPublished"

	query := `SELECT ` + localizedColumns + fmt.Sprintf(localizedFrom, 2) + ` WHERE n.status = $1`
	args := []any{models.StatusPublished, filter.Lang}
	order := ` ORDER BY n.published_at DESC NULLS LAST, n.id DESC`
	if filter.Category != nil {
		args = append(args, *filter.Category)
		query += fmt.Sprintf(` AND n.category = $%d`, len(args))
		order = ` ORDER BY n.main_event DESC, n.published_at DESC NULLS LAST, n.id DESC`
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

// ListPublishedSitemap lists every published article's slug, headlines and dates with its
// original and done translation languages in site order.
func (r *NewsRepo) ListPublishedSitemap(ctx context.Context) ([]models.SitemapArticle, error) {
	const fc = "newsRepo_ListPublishedSitemap"

	rows, err := r.pool.Query(ctx, `SELECT n.slug, n.language, n.title, n.published_at,
		GREATEST(n.updated_at, max(t.updated_at) FILTER (WHERE t.status = 'done')),
		COALESCE(array_agg(t.lang ORDER BY t.lang) FILTER (WHERE t.status = 'done'), '{}'),
		COALESCE(array_agg(t.title ORDER BY t.lang) FILTER (WHERE t.status = 'done'), '{}')
		FROM news n
		LEFT JOIN news_translations t ON t.news_id = n.id
		WHERE n.status = $1
		GROUP BY n.id
		ORDER BY n.published_at DESC NULLS LAST, n.id DESC`, models.StatusPublished)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, mapError(err, errs.ErrNewsNotFound))
	}
	defer rows.Close()

	entries := []models.SitemapArticle{}
	for rows.Next() {
		var (
			entry      models.SitemapArticle
			original   string
			title      string
			translated []string
			titles     []string
		)
		if err := rows.Scan(
			&entry.Slug, &original, &title, &entry.PublishedAt, &entry.UpdatedAt, &translated, &titles,
		); err != nil {
			return nil, fmt.Errorf("%s: scan: %w", fc, err)
		}
		done := make(map[string]string, len(translated))
		for i, lang := range translated {
			done[lang] = titles[i]
		}
		done[original] = title
		entry.Titles = make(map[models.Lang]string, len(done))
		for _, lang := range models.Langs {
			if text, ok := done[string(lang)]; ok {
				entry.Langs = append(entry.Langs, lang)
				entry.Titles[lang] = text
			}
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: rows: %w", fc, err)
	}

	return entries, nil
}

// ListHomeFeed returns a page of the home-page cards: published articles without
// the hero pick, the newest other category main event first, then newest first.
// Texts follow filter.Lang (see GetLocalizedBySlug).
func (r *NewsRepo) ListHomeFeed(ctx context.Context, filter models.ListFilter) ([]*models.News, error) {
	const fc = "newsRepo_ListHomeFeed"

	query := `WITH ` + heroPickCTE + `,
		lead_pick AS (
			SELECT id FROM news
			WHERE status = $1 AND main_event AND id NOT IN (SELECT id FROM hero_pick)
			ORDER BY published_at DESC NULLS LAST, id DESC
			LIMIT 1
		)
		SELECT ` + localizedColumns + fmt.Sprintf(localizedFrom, 4) + `
		WHERE n.status = $1 AND n.id NOT IN (SELECT id FROM hero_pick)
		ORDER BY n.id IN (SELECT id FROM lead_pick) DESC, n.published_at DESC NULLS LAST, n.id DESC
		LIMIT $2 OFFSET $3`

	rows, err := r.pool.Query(ctx, query, models.StatusPublished, filter.Limit, filter.Offset, filter.Lang)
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
// Texts follow lang (see GetLocalizedBySlug).
func (r *NewsRepo) GetHero(ctx context.Context, lang models.Lang) (*models.News, error) {
	const fc = "newsRepo_GetHero"

	query := `WITH ` + heroPickCTE + `
		SELECT ` + localizedColumns + fmt.Sprintf(localizedFrom, 2) + ` WHERE n.id IN (SELECT id FROM hero_pick)`

	news, err := scanNews(r.pool.QueryRow(ctx, query, models.StatusPublished, lang))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, mapError(err, errs.ErrNewsNotFound))
	}

	return news, nil
}

// SearchPublished returns up to limit published articles whose title in lang (the done
// translation, else the original) contains query or one of whose tags in lang equals query
// ignoring case; texts follow lang.
// Case folding (ILIKE, lower) follows the database collation: the database must use a UTF-8
// collation for Cyrillic search to stay case-insensitive.
func (r *NewsRepo) SearchPublished(
	ctx context.Context,
	query string,
	lang models.Lang,
	limit int,
) ([]*models.News, error) {
	const fc = "newsRepo_SearchPublished"

	rows, err := r.pool.Query(
		ctx,
		`SELECT `+localizedColumns+fmt.Sprintf(localizedFrom, 4)+`
		WHERE n.status = $1 AND (COALESCE(t.title, n.title) ILIKE '%' || $2 || '%' ESCAPE '\'
			OR EXISTS (SELECT 1 FROM unnest(COALESCE(t.tags, n.tags)) AS tag WHERE lower(tag) = lower($5)))
		ORDER BY n.published_at DESC NULLS LAST, n.id DESC LIMIT $3`,
		models.StatusPublished,
		escapeLike(query),
		limit,
		lang,
		query,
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

// FindSEODuplicates reports whether an article other than excludeID has the same title or,
// when metaDescription is not empty, the same SEO description. Case and repeated whitespace
// are ignored; uuid.Nil excludes nothing.
func (r *NewsRepo) FindSEODuplicates(
	ctx context.Context,
	excludeID uuid.UUID,
	title string,
	metaDescription string,
) (models.SEODuplicates, error) {
	const fc = "newsRepo_FindSEODuplicates"

	var duplicates models.SEODuplicates
	err := r.pool.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM news WHERE id <> $1 AND `+seoKeySQL("title")+` = `+seoKeySQL("$2")+`),
		$3 <> '' AND EXISTS (SELECT 1 FROM news WHERE id <> $1
			AND `+seoKeySQL("meta_description")+` = `+seoKeySQL("$3")+`)`,
		excludeID, title, strings.TrimSpace(metaDescription),
	).Scan(&duplicates.Title, &duplicates.MetaDescription)
	if err != nil {
		return models.SEODuplicates{}, fmt.Errorf("%s: %w", fc, err)
	}

	return duplicates, nil
}

// ListArchiveImages lists the stored covers, article photos and archive uploads whose URL starts with
// one of urlPrefixes and whose article title, caption or author contains query (case-insensitive;
// empty matches all): newest article or upload first, a cover before its article's photos.
func (r *NewsRepo) ListArchiveImages(
	ctx context.Context,
	urlPrefixes []string,
	query string,
	limit int,
	offset int,
) ([]*models.ArchiveImage, error) {
	const fc = "newsRepo_ListArchiveImages"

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
func (r *NewsRepo) AddArchiveImage(ctx context.Context, image *models.ArchiveImage) error {
	const fc = "newsRepo_AddArchiveImage"

	err := r.pool.QueryRow(ctx, `INSERT INTO archive_images (url, caption, author) VALUES ($1, $2, $3)
		RETURNING created_at`, image.URL, image.Caption, image.Author).Scan(&image.NewsCreatedAt)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}

	return nil
}

// SlugTaken reports a slug that an article other than excludeID uses now or used before.
func (r *NewsRepo) SlugTaken(ctx context.Context, slug string, excludeID uuid.UUID) (bool, error) {
	const fc = "newsRepo_SlugTaken"

	var taken bool
	err := r.pool.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM news WHERE slug = $1 AND id <> $2)
		OR EXISTS (SELECT 1 FROM news_slug_history WHERE slug = $1 AND news_id <> $2)`,
		slug, excludeID,
	).Scan(&taken)
	if err != nil {
		return false, fmt.Errorf("%s: %w", fc, err)
	}

	return taken, nil
}

// Update overwrites all editable fields of the article with news.ID. In the same transaction
// it syncs the translations: the row of the original language is removed, missing rows are
// added pending, and automatic rows made from a different original become pending again.
// An untouched plain text stays stored as it was, so its translations are not made again.
func (r *NewsRepo) Update(ctx context.Context, news *models.News) error {
	const fc = "newsRepo_Update"

	err := r.inTx(ctx, news, func(tx pgx.Tx) error {
		var (
			previous string
			text     string
			format   models.TextFormat
		)
		err := tx.QueryRow(ctx, `SELECT slug, text, text_format FROM news WHERE id = $1 FOR UPDATE`, news.ID).
			Scan(&previous, &text, &format)
		if err != nil {
			return err
		}
		stored := *news
		if format == models.TextFormatPlain && news.Text == richtext.SanitizeHTML(richtext.PlainToHTML(text)) {
			stored.Text, stored.TextFormat = text, format
		}
		if stored.Text != text && richtext.SameWithoutMarkers(news.Text, richtext.Normalize(text, format)) {
			if err := moveTranslations(ctx, tx, &stored); err != nil {
				return err
			}
		}
		if previous != news.Slug {
			if err := claimSlug(ctx, tx, news); err != nil {
				return err
			}
		}
		if err := updateNews(ctx, tx, &stored); err != nil {
			return err
		}
		if previous != news.Slug {
			// The latest owner wins an old slug, so its link opens the article that used it last.
			_, err := tx.Exec(ctx, `INSERT INTO news_slug_history (slug, news_id) VALUES ($1, $2)
				ON CONFLICT (slug) DO UPDATE SET news_id = EXCLUDED.news_id, created_at = now()`,
				previous, news.ID)
			if err != nil {
				return fmt.Errorf("record old slug: %w", err)
			}
		}

		return syncTranslations(ctx, tx, news.ID)
	})
	if err != nil {
		return fmt.Errorf("%s: %w", fc, mapError(err, errs.ErrNewsNotFound))
	}

	return nil
}

// ListDue returns the scheduled drafts planned for now or earlier, earliest first.
func (r *NewsRepo) ListDue(ctx context.Context, now time.Time) ([]*models.News, error) {
	const fc = "newsRepo_ListDue"

	rows, err := r.pool.Query(ctx,
		`SELECT `+newsColumns+` FROM news WHERE publish_at <= $1 ORDER BY publish_at, id`, now)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	items, err := collectNews(rows)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return items, nil
}

// PublishScheduled makes a scheduled draft public as of its planned time, taking over its
// unique flags. False means the article changed after news was read, so nothing was written.
func (r *NewsRepo) PublishScheduled(ctx context.Context, news *models.News) (bool, error) {
	const fc = "newsRepo_PublishScheduled"

	published := *news
	published.Status = models.StatusPublished
	err := r.inTx(ctx, &published, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE news SET status = 'published', published_at = publish_at,
			publish_at = NULL, updated_at = now()
			WHERE id = $1 AND updated_at = $2 AND publish_at IS NOT NULL`, news.ID, news.UpdatedAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errs.ErrNewsNotFound
		}

		return nil
	})
	if errors.Is(err, errs.ErrNewsNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", fc, err)
	}

	return true, nil
}

// inTx writes the article in one transaction. A published article that takes a unique
// flag (category main event, site hero) locks the table and clears the previous holder first.
func (r *NewsRepo) inTx(
	ctx context.Context,
	news *models.News,
	write func(pgx.Tx) error,
) (err error) {
	const fc = "newsRepo_inTx"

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

	takesFlag := news.Status == models.StatusPublished && (news.MainEvent || news.Hero)
	if takesFlag {
		if _, err = tx.Exec(ctx, `LOCK TABLE news IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return fmt.Errorf("%s: lock: %w", fc, err)
		}
	}
	if takesFlag && news.MainEvent {
		if _, err = tx.Exec(ctx, `UPDATE news SET main_event = FALSE
			WHERE status = 'published' AND main_event = TRUE AND category = $1`, news.Category); err != nil {
			return fmt.Errorf("%s: clear main event: %w", fc, err)
		}
	}
	if takesFlag && news.Hero {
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

// claimSlug lets news take its slug: another article's old slug is a conflict, and the
// article's own old slug leaves the history since it becomes current again.
func claimSlug(ctx context.Context, tx pgx.Tx, news *models.News) error {
	var owner uuid.UUID
	err := tx.QueryRow(ctx, `SELECT news_id FROM news_slug_history WHERE slug = $1 FOR UPDATE`, news.Slug).Scan(&owner)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("claim slug: %w", err)
	case owner != news.ID:
		return fmt.Errorf("slug %q is an old slug of another article: %w", news.Slug, errs.ErrConflict)
	}

	if _, err := tx.Exec(ctx, `DELETE FROM news_slug_history WHERE slug = $1`, news.Slug); err != nil {
		return fmt.Errorf("claim slug: %w", err)
	}

	return nil
}

func insertNews(ctx context.Context, db commandExecutor, news *models.News) error {
	const fc = "newsRepo_insertNews"

	query := `INSERT INTO news
		(id, slug, category, title, tab_title, description, text, language, status,
		main_event, hero, cover_url, source, source_url, video_kind, video_url,
		image_urls, publish_at, published_at, created_at, updated_at,
		meta_description, tags, cover_caption, cover_author, image_captions, image_authors,
		text_format, video_caption)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20,
		$21, $22, $23, $24, $25, $26, $27, $28, $29)`

	videoKind, videoURL := videoValues(news.Video)
	_, err := db.Exec(ctx, query,
		news.ID, news.Slug, news.Category, news.Title, news.TabTitle, news.Description,
		news.Text, news.Language, news.Status, news.MainEvent, news.Hero,
		news.CoverURL, news.Source, news.SourceURL, videoKind, videoURL,
		textArray(news.ImageURLs), news.PublishAt, news.PublishedAt, news.CreatedAt, news.UpdatedAt,
		news.MetaDescription, textArray(news.Tags), news.CoverCaption, news.CoverAuthor,
		alignedArray(news.ImageCaptions, len(news.ImageURLs)), alignedArray(news.ImageAuthors, len(news.ImageURLs)),
		news.TextFormat, news.VideoCaption,
	)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}

	return nil
}

// moveTranslations saves a text whose only change is the places of its photos and keeps the
// translations of the previous text as made from this one, so they are not queued again.
func moveTranslations(ctx context.Context, tx pgx.Tx, news *models.News) error {
	const fc = "newsRepo_moveTranslations"

	var previous string
	if err := tx.QueryRow(ctx, `SELECT `+sourceHashSQL+` FROM news n WHERE n.id = $1`, news.ID).Scan(&previous); err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}
	_, err := tx.Exec(ctx, `UPDATE news SET text = $2, text_format = $3 WHERE id = $1`, news.ID, news.Text, news.TextFormat)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}
	_, err = tx.Exec(ctx, `UPDATE news_translations t SET source_hash = `+sourceHashSQL+` FROM news n
		WHERE n.id = $1 AND t.news_id = n.id AND t.source_hash = $2`, news.ID, previous)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}

	return nil
}

// syncTranslations keeps the translation rows of the article in step with its original inside
// the save transaction: no video caption without a video, no row for the original language, a
// row for every other one, and automatic rows made from another original queued again.
func syncTranslations(ctx context.Context, tx pgx.Tx, newsID uuid.UUID) error {
	const fc = "newsRepo_syncTranslations"

	statements := []string{
		`UPDATE news_translations t SET video_caption = '' FROM news n
			WHERE n.id = $1 AND t.news_id = n.id AND n.video_kind IS NULL AND t.video_caption <> ''`,
		`DELETE FROM news_translations t USING news n
			WHERE n.id = $1 AND t.news_id = n.id AND t.lang = n.language`,
		`INSERT INTO news_translations (news_id, lang, status, source_hash)
			SELECT n.id, l.lang, 'pending', ` + sourceHashSQL + `
			FROM news n CROSS JOIN (VALUES ('ua'), ('ru'), ('en')) AS l (lang)
			WHERE n.id = $1 AND l.lang <> n.language
			ON CONFLICT (news_id, lang) DO NOTHING`,
		`UPDATE news_translations t SET status = 'pending', attempts = 0, next_try_at = now(),
			error = '', source_hash = ` + sourceHashSQL + `, updated_at = now()
			FROM news n
			WHERE n.id = $1 AND t.news_id = n.id AND NOT t.manual AND t.source_hash <> ` + sourceHashSQL,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(ctx, statement, newsID); err != nil {
			return fmt.Errorf("%s: %w", fc, err)
		}
	}

	return nil
}

func scanNews(row scanner) (*models.News, error) {
	var (
		news      models.News
		videoKind *string
		videoURL  string
		original  string
	)

	err := row.Scan(
		&news.ID, &news.Slug, &news.Category, &news.Title, &news.TabTitle, &news.Description,
		&news.Text, &news.Language, &news.Status, &news.Views,
		&news.MainEvent, &news.Hero, &news.CoverURL, &news.Source, &news.SourceURL, &videoKind, &videoURL,
		&news.ImageURLs, &news.PublishAt, &news.PublishedAt, &news.CreatedAt, &news.UpdatedAt,
		&news.MetaDescription, &news.Tags, &news.CoverCaption, &news.CoverAuthor,
		&news.ImageCaptions, &news.ImageAuthors, &news.TextFormat, &news.VideoCaption, &original,
	)
	if err != nil {
		return nil, err
	}
	if videoKind != nil {
		news.Video = &models.Video{Kind: models.VideoKind(*videoKind), URL: videoURL}
	}
	news.Text = richtext.Normalize(news.Text, news.TextFormat)
	if original != "" {
		news.Text = richtext.PlaceMarkers(news.Text, richtext.SanitizeHTML(original))
	}
	news.TextFormat = models.TextFormatHTML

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
		slug = $2, category = $3, title = $4, tab_title = $5, description = $6, text = $7,
		language = $8, status = $9, main_event = $10, hero = $11, cover_url = $12,
		source = $13, source_url = $14, video_kind = $15, video_url = $16,
		image_urls = $17, publish_at = $18, published_at = $19, updated_at = $20,
		meta_description = $21, tags = $22, cover_caption = $23, cover_author = $24,
		image_captions = $25, image_authors = $26, text_format = $27, video_caption = $28
		WHERE id = $1`

	videoKind, videoURL := videoValues(news.Video)
	tag, err := db.Exec(ctx, query,
		news.ID, news.Slug, news.Category, news.Title, news.TabTitle, news.Description, news.Text,
		news.Language, news.Status, news.MainEvent, news.Hero, news.CoverURL,
		news.Source, news.SourceURL, videoKind, videoURL, textArray(news.ImageURLs),
		news.PublishAt, news.PublishedAt, news.UpdatedAt,
		news.MetaDescription, textArray(news.Tags), news.CoverCaption, news.CoverAuthor,
		alignedArray(news.ImageCaptions, len(news.ImageURLs)), alignedArray(news.ImageAuthors, len(news.ImageURLs)),
		news.TextFormat, news.VideoCaption,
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

// seoKeySQL normalizes a text expression for SEO uniqueness: trimmed, inner whitespace
// collapsed, lower-cased.
func seoKeySQL(expr string) string {
	return `lower(btrim(regexp_replace(` + expr + `::text, '\s+', ' ', 'g')))`
}

// textArray maps a list onto a NOT NULL array column; nil becomes empty.
func textArray(values []string) []string {
	if values == nil {
		return []string{}
	}

	return values
}

// alignedArray returns exactly n values for a column kept aligned with image_urls:
// missing entries are empty, extra ones are dropped.
func alignedArray(values []string, n int) []string {
	result := make([]string, n)
	copy(result, values)

	return result
}
