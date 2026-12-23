package fallback_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/service"
	"github.com/maxaixs/mandat/backend/internal/storage/fallback"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	cloudBase  = "https://cdn.example.com"
	serverBase = "https://mandat.example/media"
)

var (
	_ service.MediaStorage = (*fallback.Store)(nil)
	_ service.ImageStorage = (*fallback.Store)(nil)
)

var errCloudDown = errors.New("cloud is down")

var jpegData = []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01}

// fakeCloud is a MediaStorage double: every method records its keys; the errors and hooks script it.
type fakeCloud struct {
	uploadErr error
	// uploadErrs overrides uploadErr for single keys.
	uploadErrs map[string]error
	hang       bool
	deleteErr  error
	// deleteErrs overrides deleteErr for single keys.
	deleteErrs map[string]error
	// onUpload runs while an upload is in flight, before the object appears.
	onUpload func(key string)
	// objects are the keys the cloud holds after successful calls.
	objects map[string]bool

	uploadKeys  []string
	uploadTypes []string
	uploadBody  []byte
	deleteKeys  []string
	inspected   []string
	downloaded  []string
	copied      [][2]string
	presigned   []string
}

func (c *fakeCloud) Upload(ctx context.Context, key string, body io.Reader, contentType string) (string, error) {
	c.uploadKeys = append(c.uploadKeys, key)
	c.uploadTypes = append(c.uploadTypes, contentType)
	// The body is consumed before the failure, as a real request does.
	c.uploadBody, _ = io.ReadAll(body)
	if c.hang {
		<-ctx.Done()

		return "", ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err, ok := c.uploadErrs[key]; ok {
		return "", err
	}
	if c.uploadErr != nil {
		return "", c.uploadErr
	}
	if c.onUpload != nil {
		c.onUpload(key)
	}
	if c.objects == nil {
		c.objects = map[string]bool{}
	}
	c.objects[key] = true

	return cloudBase + "/" + key, nil
}

func (c *fakeCloud) Delete(ctx context.Context, key string) error {
	c.deleteKeys = append(c.deleteKeys, key)
	if c.hang {
		<-ctx.Done()

		return ctx.Err()
	}
	if err, ok := c.deleteErrs[key]; ok {
		return err
	}
	if c.deleteErr != nil {
		return c.deleteErr
	}
	delete(c.objects, key)

	return nil
}

func (c *fakeCloud) PresignPut(_ context.Context, key string, _ string, _ int64, _ time.Duration) (string, error) {
	c.presigned = append(c.presigned, key)

	return "https://presigned.example/" + key, nil
}

func (c *fakeCloud) Inspect(_ context.Context, key string, _ int) (int64, []byte, error) {
	c.inspected = append(c.inspected, key)

	return 100, []byte("cloud"), nil
}

func (c *fakeCloud) Copy(_ context.Context, srcKey string, dstKey string) (string, error) {
	c.copied = append(c.copied, [2]string{srcKey, dstKey})

	return cloudBase + "/" + dstKey, nil
}

func (c *fakeCloud) Download(_ context.Context, key string, _ int64) ([]byte, error) {
	c.downloaded = append(c.downloaded, key)

	return []byte("cloud"), nil
}

// fakeFiles is an in-memory fallback.Files keeping the insertion order.
type fakeFiles struct {
	mu      sync.Mutex
	files   map[string]models.MediaFile
	created map[string]time.Time
	order   []string

	saveErr, getErr, deleteErr, listErr, pendingErr error
	queueErr                                        error

	// deletions are the queued keys, oldest first.
	deletions []string

	pendingBefore []time.Time
}

func newFakeFiles() *fakeFiles {
	return &fakeFiles{files: map[string]models.MediaFile{}, created: map[string]time.Time{}}
}

func (f *fakeFiles) Save(ctx context.Context, file models.MediaFile) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.saveErr != nil {
		return f.saveErr
	}
	if _, ok := f.files[file.Key]; ok {
		return errs.ErrConflict
	}
	f.add(file, time.Now())

	return nil
}

func (f *fakeFiles) Get(_ context.Context, key string) (*models.MediaFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return nil, f.getErr
	}
	file, ok := f.files[key]
	if !ok {
		return nil, errs.ErrObjectNotFound
	}

	return &file, nil
}

func (f *fakeFiles) Delete(_ context.Context, key string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteErr != nil {
		return false, f.deleteErr
	}
	_, ok := f.files[key]
	delete(f.files, key)
	f.order = slices.DeleteFunc(f.order, func(k string) bool { return k == key })

	return ok, nil
}

func (f *fakeFiles) ListStored(_ context.Context, limit int) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.listErr != nil {
		return nil, f.listErr
	}
	var keys []string
	for _, key := range f.order {
		if !strings.HasPrefix(key, "pending/") && len(keys) < limit {
			keys = append(keys, key)
		}
	}

	return keys, nil
}

func (f *fakeFiles) DeletePending(_ context.Context, before time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pendingBefore = append(f.pendingBefore, before)
	if f.pendingErr != nil {
		return 0, f.pendingErr
	}
	var removed int64
	for _, key := range slices.Clone(f.order) {
		if strings.HasPrefix(key, "pending/") && f.created[key].Before(before) {
			delete(f.files, key)
			f.order = slices.DeleteFunc(f.order, func(k string) bool { return k == key })
			removed++
		}
	}

	return removed, nil
}

func (f *fakeFiles) QueueDeletion(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.queueErr != nil {
		return f.queueErr
	}
	if !slices.Contains(f.deletions, key) {
		f.deletions = append(f.deletions, key)
	}

	return nil
}

func (f *fakeFiles) DeletionQueued(_ context.Context, key string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Contains(f.deletions, key), nil
}

func (f *fakeFiles) ListDeletions(_ context.Context, limit int) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.deletions[:min(limit, len(f.deletions))]), nil
}

func (f *fakeFiles) FinishDeletion(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletions = slices.DeleteFunc(f.deletions, func(k string) bool { return k == key })

	return nil
}

// queued returns the keys still waiting for their deletion.
func (f *fakeFiles) queued() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.deletions)
}

func (f *fakeFiles) put(file models.MediaFile, created time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.add(file, created)
}

// add stores a file; the caller holds mu.
func (f *fakeFiles) add(file models.MediaFile, created time.Time) {
	f.files[file.Key] = file
	f.created[file.Key] = created
	f.order = append(f.order, file.Key)
}

func (f *fakeFiles) seed(key string) {
	f.put(models.MediaFile{Key: key, ContentType: "image/jpeg", Data: jpegData}, time.Now())
}

func newStore(cloud *fakeCloud, files *fakeFiles) *fallback.Store {
	return fallback.New(cloud, files, slog.New(slog.DiscardHandler), cloudBase, serverBase)
}

func upload(ctx context.Context, store *fallback.Store, key string) (string, error) {
	return store.Upload(ctx, key, bytes.NewReader(jpegData), "image/jpeg")
}

// keptKey turns a server URL back into the key of the kept file.
func keptKey(t *testing.T, rawURL string) string {
	t.Helper()

	require.True(t, strings.HasPrefix(rawURL, serverBase+"/"), "not a server URL: %s", rawURL)
	key, err := url.PathUnescape(strings.TrimPrefix(rawURL, serverBase+"/"))
	require.NoError(t, err)

	return key
}

func TestUpload_CloudSuccessKeepsNothing(t *testing.T) {
	cloud, files := &fakeCloud{}, newFakeFiles()

	got, err := upload(context.Background(), newStore(cloud, files), "covers/a.jpg")

	require.NoError(t, err)
	assert.Equal(t, cloudBase+"/covers/a.jpg", got)
	assert.Equal(t, []string{"covers/a.jpg"}, cloud.uploadKeys)
	assert.Equal(t, []string{"image/jpeg"}, cloud.uploadTypes)
	assert.Equal(t, jpegData, cloud.uploadBody)
	assert.Empty(t, files.files)
}

func TestUpload_CloudFailureKeepsTheFile(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{name: "network error", err: errCloudDown},
		{name: "cloud deadline", err: context.DeadlineExceeded},
		{name: "service unavailable", err: errs.ErrServiceUnavailable},
		{name: "unclassified object error", err: errs.ErrObjectNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cloud, files := &fakeCloud{uploadErr: tt.err}, newFakeFiles()
			var logs bytes.Buffer
			store := fallback.New(cloud, files, slog.New(slog.NewTextHandler(&logs, nil)), cloudBase, serverBase)

			got, err := upload(context.Background(), store, "covers/a.jpg")

			require.NoError(t, err)
			key := keptKey(t, got)
			assert.Regexp(t, `^covers/a-[0-9a-f]{8}\.jpg$`, key)
			assert.Equal(t, models.MediaFile{Key: key, ContentType: "image/jpeg", Data: jpegData}, files.files[key])
			assert.Contains(t, logs.String(), "level=WARN")
		})
	}
}

func TestUpload_ErrorsPassThrough(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{name: "rejected content", err: errs.NewValidationError("cover", "bad")},
		{name: "invalid input", err: errs.ErrInvalidInput},
		{name: "too large", err: errs.ErrPayloadTooLarge},
		{name: "taken key", err: errs.ErrConflict},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cloud, files := &fakeCloud{uploadErr: tt.err}, newFakeFiles()
			store := newStore(cloud, files)

			_, err := upload(context.Background(), store, "covers/a.jpg")

			require.ErrorIs(t, err, tt.err)
			assert.Empty(t, files.files)

			cloud.uploadErr = nil
			_, err = upload(context.Background(), store, "covers/b.jpg")
			require.NoError(t, err)
			assert.Len(t, cloud.uploadKeys, 2, "a rejection is not an outage: the cloud is not skipped")
		})
	}
}

func TestUpload_CancelledCallerIsNotAFallback(t *testing.T) {
	cloud, files := &fakeCloud{}, newFakeFiles()
	store := newStore(cloud, files)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := upload(ctx, store, "covers/a.jpg")

	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, files.files)

	got, err := upload(context.Background(), store, "covers/b.jpg")
	require.NoError(t, err)
	assert.Equal(t, cloudBase+"/covers/b.jpg", got, "a cancelled caller must not start the cloud skip")
}

func TestUpload_KeptKeys(t *testing.T) {
	store := newStore(&fakeCloud{uploadErr: errCloudDown}, newFakeFiles())
	ctx := context.Background()

	t.Run("a suffix keeps names apart", func(t *testing.T) {
		first, err := upload(ctx, store, "images/photo.jpg")
		require.NoError(t, err)
		second, err := upload(ctx, store, "images/photo.jpg")
		require.NoError(t, err)

		assert.Regexp(t, `^images/photo-[0-9a-f]{8}\.jpg$`, keptKey(t, first))
		assert.NotEqual(t, first, second)
	})

	t.Run("a pending key stays as it is", func(t *testing.T) {
		const key = "pending/images/0123456789abcdef0123456789abcdef.jpg"

		got, err := upload(ctx, store, key)

		require.NoError(t, err)
		assert.Equal(t, serverBase+"/"+key, got)
	})

	t.Run("a Cyrillic key is escaped in the URL", func(t *testing.T) {
		got, err := upload(ctx, store, "covers/Кіт на даху.jpg")

		require.NoError(t, err)
		key := keptKey(t, got)
		assert.Regexp(t, `^covers/Кіт на даху-[0-9a-f]{8}\.jpg$`, key)
		assert.Equal(t, serverBase+"/covers/"+url.PathEscape(strings.TrimPrefix(key, "covers/")), got)
	})
}

func TestUpload_FilesFailureIsReturned(t *testing.T) {
	files := newFakeFiles()
	files.saveErr = errors.New("db down")

	_, err := upload(context.Background(), newStore(&fakeCloud{uploadErr: errCloudDown}, files), "covers/a.jpg")

	require.ErrorContains(t, err, "db down")
}

func TestUpload_CloudIsSkippedForAMinuteAfterAFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cloud, files := &fakeCloud{uploadErr: errCloudDown}, newFakeFiles()
		store := newStore(cloud, files)
		ctx := context.Background()

		_, err := upload(ctx, store, "covers/a.jpg")
		require.NoError(t, err)
		cloud.uploadErr = nil

		time.Sleep(59 * time.Second)
		got, err := upload(ctx, store, "covers/b.jpg")
		require.NoError(t, err)
		keptKey(t, got)
		assert.Len(t, cloud.uploadKeys, 1, "the cloud is not called during the skip")

		time.Sleep(2 * time.Second)
		got, err = upload(ctx, store, "covers/c.jpg")
		require.NoError(t, err)
		assert.Equal(t, cloudBase+"/covers/c.jpg", got)

		got, err = upload(ctx, store, "covers/d.jpg")
		require.NoError(t, err)
		assert.Equal(t, cloudBase+"/covers/d.jpg", got)
		assert.Len(t, cloud.uploadKeys, 3)
	})
}

func TestUpload_HangingCloudIsGivenEightSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cloud, files := &fakeCloud{hang: true}, newFakeFiles()
		store := newStore(cloud, files)
		start := time.Now()

		got, err := upload(context.Background(), store, "covers/a.jpg")

		require.NoError(t, err)
		assert.Equal(t, 8*time.Second, time.Since(start))
		assert.Equal(t, jpegData, files.files[keptKey(t, got)].Data)
	})
}

func TestReads_KeptFileWinsOverTheCloud(t *testing.T) {
	cloud, files := &fakeCloud{}, newFakeFiles()
	files.seed("covers/kept.jpg")
	store := newStore(cloud, files)
	ctx := context.Background()

	size, head, err := store.Inspect(ctx, "covers/kept.jpg", 4)
	require.NoError(t, err)
	assert.Equal(t, int64(len(jpegData)), size)
	assert.Equal(t, jpegData[:4], head)

	_, head, err = store.Inspect(ctx, "covers/kept.jpg", 512)
	require.NoError(t, err)
	assert.Equal(t, jpegData, head, "a short file is returned whole")

	data, err := store.Download(ctx, "covers/kept.jpg", int64(len(jpegData)))
	require.NoError(t, err)
	assert.Equal(t, jpegData, data)

	_, err = store.Download(ctx, "covers/kept.jpg", int64(len(jpegData))-1)
	require.ErrorIs(t, err, errs.ErrPayloadTooLarge)

	assert.Empty(t, cloud.inspected)
	assert.Empty(t, cloud.downloaded)
}

func TestReads_OtherKeysComeFromTheCloud(t *testing.T) {
	cloud := &fakeCloud{}
	store := newStore(cloud, newFakeFiles())
	ctx := context.Background()

	size, head, err := store.Inspect(ctx, "covers/a.jpg", 4)
	require.NoError(t, err)
	assert.Equal(t, int64(100), size)
	assert.Equal(t, []byte("cloud"), head)

	data, err := store.Download(ctx, "covers/a.jpg", 100)
	require.NoError(t, err)
	assert.Equal(t, []byte("cloud"), data)

	got, err := store.Copy(ctx, "covers/a.jpg", "covers/b.jpg")
	require.NoError(t, err)
	assert.Equal(t, cloudBase+"/covers/b.jpg", got)
	assert.Equal(t, [][2]string{{"covers/a.jpg", "covers/b.jpg"}}, cloud.copied)

	link, err := store.PresignPut(ctx, "pending/images/x.jpg", "image/jpeg", 10, time.Minute)
	require.NoError(t, err)
	assert.Equal(t, "https://presigned.example/pending/images/x.jpg", link)
}

func TestFilesError_IsReturnedNotHidden(t *testing.T) {
	cloud, files := &fakeCloud{}, newFakeFiles()
	files.getErr = errors.New("db down")
	files.deleteErr = errors.New("db down")
	store := newStore(cloud, files)
	ctx := context.Background()

	_, _, err := store.Inspect(ctx, "covers/a.jpg", 4)
	require.ErrorContains(t, err, "db down")
	_, err = store.Download(ctx, "covers/a.jpg", 100)
	require.ErrorContains(t, err, "db down")
	_, err = store.Copy(ctx, "covers/a.jpg", "covers/b.jpg")
	require.ErrorContains(t, err, "db down")
	_, _, err = store.Open(ctx, "covers/a.jpg")
	require.ErrorContains(t, err, "db down")
	require.ErrorContains(t, store.Delete(ctx, "covers/a.jpg"), "db down")

	assert.Empty(t, cloud.inspected)
	assert.Empty(t, cloud.downloaded)
	assert.Empty(t, cloud.copied)
	assert.Empty(t, cloud.deleteKeys)
}

func TestCopy_KeptFileIsUploadedUnderTheNewKey(t *testing.T) {
	tests := []struct {
		name      string
		cloudErr  error
		wantKeyRe string
	}{
		{name: "cloud works"},
		{name: "cloud is down", cloudErr: errCloudDown, wantKeyRe: `^images/new-[0-9a-f]{8}\.jpg$`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cloud, files := &fakeCloud{uploadErr: tt.cloudErr}, newFakeFiles()
			files.seed("pending/images/a.jpg")

			got, err := newStore(cloud, files).Copy(context.Background(), "pending/images/a.jpg", "images/new.jpg")

			require.NoError(t, err)
			assert.Empty(t, cloud.copied, "the cloud does not have the source")
			assert.Equal(t, []string{"images/new.jpg"}, cloud.uploadKeys)
			assert.Equal(t, []string{"image/jpeg"}, cloud.uploadTypes)
			assert.Equal(t, jpegData, cloud.uploadBody)
			if tt.cloudErr == nil {
				assert.Equal(t, cloudBase+"/images/new.jpg", got)

				return
			}
			key := keptKey(t, got)
			assert.Regexp(t, tt.wantKeyRe, key)
			assert.Equal(t, jpegData, files.files[key].Data)
		})
	}
}

func TestDelete(t *testing.T) {
	ctx := context.Background()

	t.Run("a kept file is removed from the files only", func(t *testing.T) {
		cloud, files := &fakeCloud{}, newFakeFiles()
		files.seed("covers/a.jpg")

		require.NoError(t, newStore(cloud, files).Delete(ctx, "covers/a.jpg"))

		assert.Empty(t, files.files)
		assert.Empty(t, cloud.deleteKeys)
	})

	t.Run("another key is removed from the cloud", func(t *testing.T) {
		cloud, files := &fakeCloud{}, newFakeFiles()

		require.NoError(t, newStore(cloud, files).Delete(ctx, "covers/a.jpg"))

		assert.Equal(t, []string{"covers/a.jpg"}, cloud.deleteKeys)
		assert.Empty(t, files.queued(), "a carried out deletion is finished")
	})

	t.Run("a cloud failure leaves the deletion queued and starts the skip", func(t *testing.T) {
		cloud, files := &fakeCloud{deleteErr: errCloudDown}, newFakeFiles()
		var logs bytes.Buffer
		store := fallback.New(cloud, files, slog.New(slog.NewTextHandler(&logs, nil)), cloudBase, serverBase)

		require.NoError(t, store.Delete(ctx, "covers/a.jpg"))
		require.NoError(t, store.Delete(ctx, "covers/b.jpg"))

		assert.Equal(t, []string{"covers/a.jpg"}, cloud.deleteKeys, "the second one does not wait for the cloud")
		assert.Equal(t, []string{"covers/a.jpg", "covers/b.jpg"}, files.queued())
		assert.Contains(t, logs.String(), "level=WARN")

		cloud.deleteErr = nil
		require.NoError(t, store.Sync(ctx))
		assert.Equal(t, []string{"covers/a.jpg", "covers/a.jpg", "covers/b.jpg"}, cloud.deleteKeys)
		assert.Empty(t, files.queued())
	})

	t.Run("queued while the cloud is skipped", func(t *testing.T) {
		cloud, files := &fakeCloud{uploadErr: errCloudDown}, newFakeFiles()
		store := newStore(cloud, files)
		_, err := upload(ctx, store, "covers/a.jpg")
		require.NoError(t, err)

		require.NoError(t, store.Delete(ctx, "covers/b.jpg"))

		assert.Empty(t, cloud.deleteKeys)
		assert.Equal(t, []string{"covers/b.jpg"}, files.queued())

		cloud.uploadErr = nil
		require.NoError(t, store.Sync(ctx))
		assert.Equal(t, []string{"covers/b.jpg"}, cloud.deleteKeys)
		assert.Empty(t, files.queued())
	})

	t.Run("a kept file's cloud copy is removed by the next sync", func(t *testing.T) {
		cloud := &fakeCloud{objects: map[string]bool{"covers/a.jpg": true}}
		files := newFakeFiles()
		files.seed("covers/a.jpg")
		store := newStore(cloud, files)

		require.NoError(t, store.Delete(ctx, "covers/a.jpg"))
		assert.Equal(t, []string{"covers/a.jpg"}, files.queued())

		require.NoError(t, store.Sync(ctx))
		assert.Empty(t, cloud.objects)
		assert.Empty(t, files.files)
		assert.Empty(t, files.queued())
		assert.Empty(t, cloud.uploadKeys, "a deleted file is not moved")
	})

	t.Run("a file deleted while it is being moved goes in the next round", func(t *testing.T) {
		cloud, files := &fakeCloud{}, newFakeFiles()
		files.seed("covers/a.jpg")
		store := newStore(cloud, files)
		var deleteErr error
		cloud.onUpload = func(key string) { deleteErr = store.Delete(ctx, key) }

		require.NoError(t, store.Sync(ctx))
		require.NoError(t, deleteErr)
		require.Equal(t, []string{"covers/a.jpg"}, cloud.uploadKeys)

		require.NoError(t, store.Sync(ctx))
		assert.Empty(t, cloud.objects)
		assert.Empty(t, files.files)
		assert.Empty(t, files.queued())
	})

	t.Run("a queue failure is returned and nothing is removed", func(t *testing.T) {
		cloud, files := &fakeCloud{}, newFakeFiles()
		files.seed("covers/a.jpg")
		files.queueErr = errors.New("db down")

		require.ErrorContains(t, newStore(cloud, files).Delete(ctx, "covers/a.jpg"), "db down")

		assert.Contains(t, files.files, "covers/a.jpg")
		assert.Empty(t, cloud.deleteKeys)
	})

	t.Run("a hanging cloud is given eight seconds", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			files := newFakeFiles()
			store := newStore(&fakeCloud{hang: true}, files)
			start := time.Now()

			err := store.Delete(context.Background(), "covers/a.jpg")

			require.NoError(t, err)
			assert.Equal(t, 8*time.Second, time.Since(start))
			assert.Equal(t, []string{"covers/a.jpg"}, files.queued())
		})
	})
}

func TestUpload_QueuedKeyIsTaken(t *testing.T) {
	cloud, files := &fakeCloud{deleteErr: errCloudDown}, newFakeFiles()
	store := newStore(cloud, files)
	ctx := context.Background()
	require.NoError(t, store.Delete(ctx, "covers/a.jpg"))

	_, err := upload(ctx, store, "covers/a.jpg")

	require.ErrorIs(t, err, errs.ErrConflict)
	assert.Empty(t, cloud.uploadKeys)
	assert.Empty(t, files.files)

	cloud.deleteErr = nil
	require.NoError(t, store.Sync(ctx))
	_, err = upload(ctx, store, "covers/a.jpg")
	require.NoError(t, err, "a finished deletion frees the key")
}

func TestUpload_LongKeptNameStaysWithinTheLimit(t *testing.T) {
	store := newStore(&fakeCloud{uploadErr: errCloudDown}, newFakeFiles())
	long := strings.Repeat("я", service.MaxFileNameLen)

	got, err := upload(context.Background(), store, "covers/"+long+".jpg")

	require.NoError(t, err)
	name, found := strings.CutPrefix(keptKey(t, got), "covers/")
	require.True(t, found)
	name, found = strings.CutSuffix(name, ".jpg")
	require.True(t, found, "the extension is kept: %s", name)
	assert.Equal(t, service.MaxFileNameLen, utf8.RuneCountInString(name))
	assert.Regexp(t, "^"+strings.Repeat("я", service.MaxFileNameLen-9)+"-[0-9a-f]{8}$", name)
}

func TestOpen(t *testing.T) {
	ctx := context.Background()

	t.Run("kept file", func(t *testing.T) {
		files := newFakeFiles()
		files.seed("ad-formats/a.jpg")

		file, link, err := newStore(&fakeCloud{}, files).Open(ctx, "ad-formats/a.jpg")

		require.NoError(t, err)
		require.NotNil(t, file)
		assert.Equal(t, models.MediaFile{Key: "ad-formats/a.jpg", ContentType: "image/jpeg", Data: jpegData}, *file)
		assert.Empty(t, link)
	})

	t.Run("moved file", func(t *testing.T) {
		file, link, err := newStore(&fakeCloud{}, newFakeFiles()).Open(ctx, "images/Кіт на даху.jpg")

		require.NoError(t, err)
		assert.Nil(t, file)
		assert.Equal(t, cloudBase+"/images/"+url.PathEscape("Кіт на даху.jpg"), link)
	})

	for _, key := range []string{
		"",
		"pending/images/a.jpg",
		"videos/a.mp4",
		"other/a.jpg",
		"covers/../pending/images/a.jpg",
		"images/..",
	} {
		t.Run("refused "+key, func(t *testing.T) {
			files := newFakeFiles()
			files.seed(key)

			file, link, err := newStore(&fakeCloud{}, files).Open(ctx, key)

			require.ErrorIs(t, err, errs.ErrObjectNotFound)
			assert.Nil(t, file)
			assert.Empty(t, link)
		})
	}
}

func TestSync_MovesKeptFilesToTheCloud(t *testing.T) {
	cloud, files := &fakeCloud{}, newFakeFiles()
	files.seed("covers/a.jpg")
	files.seed("images/b.jpg")

	require.NoError(t, newStore(cloud, files).Sync(context.Background()))

	assert.Equal(t, []string{"covers/a.jpg", "images/b.jpg"}, cloud.uploadKeys, "same keys, oldest first")
	assert.Equal(t, []string{"image/jpeg", "image/jpeg"}, cloud.uploadTypes)
	assert.Equal(t, jpegData, cloud.uploadBody)
	assert.Empty(t, files.files)
}

func TestSync_ConflictMeansTheCloudHasIt(t *testing.T) {
	cloud, files := &fakeCloud{uploadErr: errs.ErrConflict}, newFakeFiles()
	files.seed("covers/a.jpg")

	require.NoError(t, newStore(cloud, files).Sync(context.Background()))

	assert.Empty(t, files.files)
}

func TestSync_RejectedFileIsSkipped(t *testing.T) {
	cloud := &fakeCloud{uploadErrs: map[string]error{"covers/bad.jpg": errs.NewValidationError("cover", "bad")}}
	files := newFakeFiles()
	files.seed("covers/bad.jpg")
	files.seed("covers/good.jpg")

	require.NoError(t, newStore(cloud, files).Sync(context.Background()))

	assert.Contains(t, files.files, "covers/bad.jpg")
	assert.NotContains(t, files.files, "covers/good.jpg")
}

func TestSync_GoesOnPastAFailingFile(t *testing.T) {
	cloud := &fakeCloud{uploadErrs: map[string]error{"covers/bad.jpg": errCloudDown}}
	files := newFakeFiles()
	files.seed("covers/bad.jpg")
	files.seed("covers/good.jpg")

	err := newStore(cloud, files).Sync(context.Background())

	require.ErrorIs(t, err, errCloudDown)
	assert.Contains(t, files.files, "covers/bad.jpg")
	assert.NotContains(t, files.files, "covers/good.jpg")
}

func TestSync_GoesOnPastAFailingDeletion(t *testing.T) {
	cloud := &fakeCloud{deleteErrs: map[string]error{"covers/bad.jpg": errCloudDown}}
	files := newFakeFiles()
	ctx := context.Background()
	require.NoError(t, files.QueueDeletion(ctx, "covers/bad.jpg"))
	require.NoError(t, files.QueueDeletion(ctx, "covers/gone.jpg"))
	files.seed("images/kept.jpg")

	err := newStore(cloud, files).Sync(ctx)

	require.ErrorIs(t, err, errCloudDown)
	assert.Equal(t, []string{"covers/bad.jpg", "covers/gone.jpg"}, cloud.deleteKeys)
	assert.Equal(t, []string{"covers/bad.jpg"}, files.queued())
	assert.Equal(t, []string{"images/kept.jpg"}, cloud.uploadKeys, "one bad deletion does not stop the moves")
	assert.Empty(t, files.files)
}

func TestSync_ThreeFailuresInARowStop(t *testing.T) {
	keys := []string{"covers/a.jpg", "covers/b.jpg", "covers/c.jpg", "covers/d.jpg", "covers/e.jpg"}

	t.Run("moves", func(t *testing.T) {
		cloud, files := &fakeCloud{uploadErr: errCloudDown}, newFakeFiles()
		for _, key := range keys {
			files.seed(key)
		}

		err := newStore(cloud, files).Sync(context.Background())

		require.ErrorIs(t, err, errCloudDown)
		assert.Equal(t, keys[:3], cloud.uploadKeys)
		assert.Len(t, files.files, len(keys))
	})

	t.Run("deletions", func(t *testing.T) {
		cloud, files := &fakeCloud{deleteErr: errCloudDown}, newFakeFiles()
		for _, key := range keys {
			require.NoError(t, files.QueueDeletion(context.Background(), key))
		}

		err := newStore(cloud, files).Sync(context.Background())

		require.ErrorIs(t, err, errCloudDown)
		assert.Equal(t, keys[:3], cloud.deleteKeys)
		assert.Equal(t, keys, files.queued())
	})

	t.Run("a success starts the count again", func(t *testing.T) {
		cloud := &fakeCloud{uploadErrs: map[string]error{
			keys[0]: errCloudDown, keys[1]: errCloudDown, keys[3]: errCloudDown, keys[4]: errCloudDown,
		}}
		files := newFakeFiles()
		for _, key := range keys {
			files.seed(key)
		}

		require.Error(t, newStore(cloud, files).Sync(context.Background()))

		assert.Equal(t, keys, cloud.uploadKeys)
	})
}

func TestSync_FailureDoesNotStartTheCloudSkip(t *testing.T) {
	cloud, files := &fakeCloud{uploadErr: errCloudDown, deleteErr: errCloudDown}, newFakeFiles()
	store := newStore(cloud, files)
	ctx := context.Background()
	require.NoError(t, files.QueueDeletion(ctx, "covers/gone.jpg"))
	files.seed("covers/a.jpg")
	require.Error(t, store.Sync(ctx))
	cloud.uploadErr, cloud.deleteErr = nil, nil

	got, err := upload(ctx, store, "covers/b.jpg")

	require.NoError(t, err)
	assert.Equal(t, cloudBase+"/covers/b.jpg", got)
}

func TestSync_SuccessfulMoveEndsTheCloudSkip(t *testing.T) {
	cloud, files := &fakeCloud{uploadErr: errCloudDown}, newFakeFiles()
	store := newStore(cloud, files)
	ctx := context.Background()
	_, err := upload(ctx, store, "covers/a.jpg")
	require.NoError(t, err)
	cloud.uploadErr = nil

	require.NoError(t, store.Sync(ctx))
	got, err := upload(ctx, store, "covers/b.jpg")

	require.NoError(t, err)
	assert.Equal(t, cloudBase+"/covers/b.jpg", got)
}

func TestSync_FilesFailureIsReturned(t *testing.T) {
	files := newFakeFiles()
	files.listErr = errors.New("db down")

	require.ErrorContains(t, newStore(&fakeCloud{}, files).Sync(context.Background()), "db down")
}

func TestSync_RemovesPendingFilesOlderThanADay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cloud, files := &fakeCloud{}, newFakeFiles()
		old := models.MediaFile{Key: "pending/images/old.jpg", ContentType: "image/jpeg", Data: jpegData}
		fresh := models.MediaFile{Key: "pending/images/fresh.jpg", ContentType: "image/jpeg", Data: jpegData}
		files.put(old, time.Now().Add(-25*time.Hour))
		files.put(fresh, time.Now().Add(-23*time.Hour))

		require.NoError(t, newStore(cloud, files).Sync(context.Background()))

		require.Len(t, files.pendingBefore, 1)
		assert.True(t, time.Now().Add(-24*time.Hour).Equal(files.pendingBefore[0]))
		assert.NotContains(t, files.files, old.Key)
		assert.Contains(t, files.files, fresh.Key)
		assert.Empty(t, cloud.uploadKeys, "pending uploads never go to the cloud")
	})
}

func TestRun_RepeatsSyncUntilCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cloud, files := &fakeCloud{}, newFakeFiles()
		store := newStore(cloud, files)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			store.Run(ctx, time.Minute)
		}()

		for _, key := range []string{"covers/a.jpg", "covers/b.jpg"} {
			synctest.Wait()
			files.seed(key)
			time.Sleep(time.Minute + time.Second)
			synctest.Wait()
			assert.NotContains(t, files.files, key)
		}

		cancel()
		<-done
	})
}

// relistingFiles lists a deletion that was finished right after it was listed.
type relistingFiles struct {
	*fakeFiles
	key string
}

func (f relistingFiles) ListDeletions(context.Context, int) ([]string, error) {
	return []string{f.key}, nil
}

func TestSync_FinishedDeletionLeavesANewFileAlone(t *testing.T) {
	cloud := &fakeCloud{}
	files := relistingFiles{fakeFiles: newFakeFiles(), key: "covers/a.jpg"}
	store := fallback.New(cloud, files, slog.New(slog.DiscardHandler), cloudBase, serverBase)

	require.NoError(t, store.Sync(context.Background()))

	assert.Empty(t, cloud.deleteKeys)
}

func TestOpen_ServesArchivePhotos(t *testing.T) {
	const key = "archive/0123456789abcdef0123456789abcdef.webp"
	ctx := context.Background()

	t.Run("kept file", func(t *testing.T) {
		files := newFakeFiles()
		files.seed(key)

		file, link, err := newStore(&fakeCloud{}, files).Open(ctx, key)

		require.NoError(t, err)
		require.NotNil(t, file)
		assert.Equal(t, key, file.Key)
		assert.Empty(t, link)
	})

	t.Run("moved file", func(t *testing.T) {
		file, link, err := newStore(&fakeCloud{}, newFakeFiles()).Open(ctx, key)

		require.NoError(t, err)
		assert.Nil(t, file)
		assert.Equal(t, cloudBase+"/"+key, link)
	})
}
