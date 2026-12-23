package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	newsrepo "github.com/maxaixs/mandat/backend/internal/repository/postgres"
)

const serverArchiveBase = "https://mandat.example/media/"

func setupMediaFileRepo(t *testing.T) (*newsrepo.MediaFileRepo, *pgxpool.Pool) {
	t.Helper()
	pool := setupPool(t)

	_, err := pool.Exec(context.Background(), "TRUNCATE media_files, media_deletions")
	require.NoError(t, err)

	return newsrepo.NewMediaFileRepo(pool), pool
}

// saveAged stores a file under key and moves its creation time to createdAt.
func saveAged(
	t *testing.T,
	repo *newsrepo.MediaFileRepo,
	pool *pgxpool.Pool,
	key string,
	createdAt time.Time,
) {
	t.Helper()
	ctx := context.Background()

	require.NoError(t, repo.Save(ctx, models.MediaFile{Key: key, ContentType: "image/jpeg", Data: []byte("x")}))
	_, err := pool.Exec(ctx, "UPDATE media_files SET created_at = $2 WHERE key = $1", key, createdAt)
	require.NoError(t, err)
}

func TestMediaFileRepo_SaveAndGet(t *testing.T) {
	repo, _ := setupMediaFileRepo(t)
	ctx := context.Background()
	file := models.MediaFile{Key: "covers/kit.jpg", ContentType: "image/jpeg", Data: []byte{0xFF, 0xD8, 0x00}}

	require.NoError(t, repo.Save(ctx, file))
	got, err := repo.Get(ctx, file.Key)

	require.NoError(t, err)
	assert.Equal(t, &file, got)

	t.Run("a taken key is a conflict and keeps the first file", func(t *testing.T) {
		err := repo.Save(ctx, models.MediaFile{Key: file.Key, ContentType: "image/png", Data: []byte("other")})

		require.ErrorIs(t, err, errs.ErrConflict)
		kept, err := repo.Get(ctx, file.Key)
		require.NoError(t, err)
		assert.Equal(t, &file, kept)
	})

	t.Run("a missing key", func(t *testing.T) {
		got, err := repo.Get(ctx, "covers/nema.jpg")

		require.ErrorIs(t, err, errs.ErrObjectNotFound)
		assert.Nil(t, got)
	})
}

func TestMediaFileRepo_Delete(t *testing.T) {
	repo, _ := setupMediaFileRepo(t)
	ctx := context.Background()
	require.NoError(t, repo.Save(ctx, models.MediaFile{Key: "covers/a.jpg", ContentType: "image/jpeg", Data: []byte("a")}))

	found, err := repo.Delete(ctx, "covers/a.jpg")
	require.NoError(t, err)
	assert.True(t, found)

	_, err = repo.Get(ctx, "covers/a.jpg")
	require.ErrorIs(t, err, errs.ErrObjectNotFound)

	found, err = repo.Delete(ctx, "covers/a.jpg")
	require.NoError(t, err)
	assert.False(t, found)
}

func TestMediaFileRepo_ListStored(t *testing.T) {
	repo, pool := setupMediaFileRepo(t)
	ctx := context.Background()
	now := time.Now().UTC()

	keys, err := repo.ListStored(ctx, 10)
	require.NoError(t, err)
	assert.Empty(t, keys)

	saveAged(t, repo, pool, "covers/a-new.jpg", now)
	saveAged(t, repo, pool, "images/z-old.jpg", now.Add(-2*time.Hour))
	saveAged(t, repo, pool, "ad-formats/m.jpg", now.Add(-time.Hour))
	saveAged(t, repo, pool, "pending/images/p.jpg", now.Add(-3*time.Hour))

	keys, err = repo.ListStored(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"images/z-old.jpg", "ad-formats/m.jpg", "covers/a-new.jpg"}, keys)

	keys, err = repo.ListStored(ctx, 2)
	require.NoError(t, err)
	assert.Equal(t, []string{"images/z-old.jpg", "ad-formats/m.jpg"}, keys)
}

func TestMediaFileRepo_DeletePending(t *testing.T) {
	repo, pool := setupMediaFileRepo(t)
	ctx := context.Background()
	now := time.Now().UTC()
	saveAged(t, repo, pool, "pending/images/old.jpg", now.Add(-48*time.Hour))
	saveAged(t, repo, pool, "pending/images/fresh.jpg", now)
	saveAged(t, repo, pool, "images/old.jpg", now.Add(-48*time.Hour))

	removed, err := repo.DeletePending(ctx, now.Add(-24*time.Hour))

	require.NoError(t, err)
	assert.Equal(t, int64(1), removed)
	_, err = repo.Get(ctx, "pending/images/old.jpg")
	require.ErrorIs(t, err, errs.ErrObjectNotFound)
	for _, key := range []string{"pending/images/fresh.jpg", "images/old.jpg"} {
		_, err = repo.Get(ctx, key)
		require.NoError(t, err, key)
	}
}

func TestMediaFileRepo_QueueDeletion(t *testing.T) {
	repo, _ := setupMediaFileRepo(t)
	ctx := context.Background()

	queued, err := repo.DeletionQueued(ctx, "covers/a.jpg")
	require.NoError(t, err)
	assert.False(t, queued)

	require.NoError(t, repo.QueueDeletion(ctx, "covers/a.jpg"))
	require.NoError(t, repo.QueueDeletion(ctx, "covers/a.jpg"), "queued twice is fine")

	queued, err = repo.DeletionQueued(ctx, "covers/a.jpg")
	require.NoError(t, err)
	assert.True(t, queued)
	keys, err := repo.ListDeletions(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"covers/a.jpg"}, keys)
}

func TestMediaFileRepo_ListDeletions(t *testing.T) {
	repo, pool := setupMediaFileRepo(t)
	ctx := context.Background()
	now := time.Now().UTC()

	keys, err := repo.ListDeletions(ctx, 10)
	require.NoError(t, err)
	assert.Empty(t, keys)

	for key, age := range map[string]time.Duration{
		"covers/a-new.jpg": 0, "images/z-old.jpg": 2 * time.Hour, "ad-formats/m.jpg": time.Hour,
	} {
		require.NoError(t, repo.QueueDeletion(ctx, key))
		_, err = pool.Exec(ctx, "UPDATE media_deletions SET created_at = $2 WHERE key = $1", key, now.Add(-age))
		require.NoError(t, err)
	}

	keys, err = repo.ListDeletions(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"images/z-old.jpg", "ad-formats/m.jpg", "covers/a-new.jpg"}, keys)

	keys, err = repo.ListDeletions(ctx, 2)
	require.NoError(t, err)
	assert.Equal(t, []string{"images/z-old.jpg", "ad-formats/m.jpg"}, keys)
}

func TestMediaFileRepo_FinishDeletion(t *testing.T) {
	repo, _ := setupMediaFileRepo(t)
	ctx := context.Background()
	require.NoError(t, repo.QueueDeletion(ctx, "covers/a.jpg"))
	require.NoError(t, repo.QueueDeletion(ctx, "covers/b.jpg"))

	require.NoError(t, repo.FinishDeletion(ctx, "covers/a.jpg"))

	keys, err := repo.ListDeletions(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, []string{"covers/b.jpg"}, keys)
	require.NoError(t, repo.FinishDeletion(ctx, "covers/nema.jpg"), "a missing key is not an error")
}

func TestArchiveRepo_ListArchiveImages_SeveralPrefixes(t *testing.T) {
	pool := setupPool(t)
	repo, archive := newsrepo.NewNewsRepo(pool), newsrepo.NewArchiveRepo(pool)
	ctx := context.Background()
	require.NoError(t, repo.Create(ctx, archiveArticle("dva", time.Now().UTC(), serverArchiveBase+"covers/dva.jpg",
		[3]string{archiveBase + "images/cloud.jpg", "", ""},
		[3]string{"https://elsewhere.example/photo.jpg", "", ""},
		[3]string{serverArchiveBase + "images/server.jpg", "", ""},
	)))

	images, err := archive.ListArchiveImages(ctx, []string{archiveBase, serverArchiveBase}, "", 10, 0)

	require.NoError(t, err)
	assert.Equal(t, []string{
		serverArchiveBase + "covers/dva.jpg",
		archiveBase + "images/cloud.jpg",
		serverArchiveBase + "images/server.jpg",
	}, archiveURLs(images))
}
