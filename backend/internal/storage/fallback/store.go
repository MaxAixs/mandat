// Package fallback keeps photos on the server while the cloud storage is unavailable and
// moves them to the cloud once it works again.
package fallback

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/service"
)

const (
	// cloudTimeout is how long an editor's request waits for the cloud.
	cloudTimeout = 8 * time.Second
	// cloudSkip is how long the cloud is left alone after a failure.
	cloudSkip = time.Minute
	// syncTimeout limits moving or deleting one file in the background.
	syncTimeout = time.Minute
	// syncBatch is how many files one Sync round deletes and moves at most.
	syncBatch = 100
	// syncMaxFailures in a row end a round: the cloud is down, not one file bad.
	syncMaxFailures = 3
	// pendingTTL is how long an unclaimed upload is kept, as in the cloud.
	pendingTTL = 24 * time.Hour
	// keySuffixBytes is the random part added to the name of a kept file.
	keySuffixBytes = 4
)

// pendingPrefix holds uploads no article has claimed yet.
const pendingPrefix = "pending/"

// publicPrefixes are the only keys Open serves.
var publicPrefixes = []string{"covers/", "images/", "archive/", "ad-formats/"}

// Files keeps files on the server. internal/repository/postgres implements it.
type Files interface {
	// Save stores a new file; a taken key is errs.ErrConflict.
	Save(ctx context.Context, file models.MediaFile) error
	// Get returns a file; a missing one is errs.ErrObjectNotFound.
	Get(ctx context.Context, key string) (*models.MediaFile, error)
	// Delete reports whether there was a file.
	Delete(ctx context.Context, key string) (bool, error)
	// ListStored returns the keys outside pending/, oldest first.
	ListStored(ctx context.Context, limit int) ([]string, error)
	// DeletePending removes the pending/ files created before the given time.
	DeletePending(ctx context.Context, before time.Time) (int64, error)
	// QueueDeletion remembers that the cloud has to remove key.
	QueueDeletion(ctx context.Context, key string) error
	// DeletionQueued reports that key still has to be removed from the cloud.
	DeletionQueued(ctx context.Context, key string) (bool, error)
	// ListDeletions returns the queued keys, oldest first.
	ListDeletions(ctx context.Context, limit int) ([]string, error)
	// FinishDeletion forgets a queued key; a missing one is not an error.
	FinishDeletion(ctx context.Context, key string) error
}

// Store is the cloud storage with the server's own files behind it.
type Store struct {
	cloud         service.MediaStorage
	files         Files
	logger        *slog.Logger
	cloudBaseURL  string
	serverBaseURL string

	mu        sync.Mutex
	skipUntil time.Time
}

// New creates a Store. cloudBaseURL is the public address of the cloud files, serverBaseURL
// the address Open is served at.
func New(
	cloud service.MediaStorage,
	files Files,
	logger *slog.Logger,
	cloudBaseURL string,
	serverBaseURL string,
) *Store {
	return &Store{
		cloud:         cloud,
		files:         files,
		logger:        logger,
		cloudBaseURL:  strings.TrimRight(cloudBaseURL, "/"),
		serverBaseURL: strings.TrimRight(serverBaseURL, "/"),
	}
}

// Upload stores body in the cloud or, when the cloud fails, on the server. The returned URL
// tells where: a file kept by the server may get another key than the one asked for. A key
// still waiting for its deletion is errs.ErrConflict, or the new file would be deleted instead.
func (s *Store) Upload(ctx context.Context, key string, body io.Reader, contentType string) (string, error) {
	const fc = "fallbackStore_Upload"

	if body == nil {
		return "", fmt.Errorf("%s: %w: nil upload body", fc, errs.ErrInvalidInput)
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return "", fmt.Errorf("%s: read upload body: %w", fc, err)
	}

	queued, err := s.files.DeletionQueued(ctx, key)
	if err != nil {
		return "", fmt.Errorf("%s: %w", fc, err)
	}
	if queued {
		return "", fmt.Errorf("%s: %w: %s is being deleted", fc, errs.ErrConflict, key)
	}

	if !s.cloudSkipped() {
		cloudCtx, cancel := context.WithTimeout(ctx, cloudTimeout)
		objectURL, err := s.cloud.Upload(cloudCtx, key, bytes.NewReader(data), contentType)
		cancel()
		switch {
		case err == nil:
			s.setCloudFailed(false)

			return objectURL, nil
		case ctx.Err() != nil, isRejection(err), errors.Is(err, errs.ErrConflict):
			return "", fmt.Errorf("%s: %w", fc, err)
		}
		s.setCloudFailed(true)
		s.logger.WarnContext(ctx, "cloud storage is unavailable, keeping files on the server",
			"fc", fc, "key", key, "error", err)
	}

	file := models.MediaFile{Key: keptKey(key), ContentType: contentType, Data: data}
	if err := s.files.Save(ctx, file); err != nil {
		return "", fmt.Errorf("%s: keep %s: %w", fc, file.Key, err)
	}

	return s.serverBaseURL + "/" + escapeKey(file.Key), nil
}

// Delete removes the file from the server and the cloud. What the cloud cannot do now stays
// queued for Sync, as does the cloud copy of a kept file: Sync may be moving it right now.
func (s *Store) Delete(ctx context.Context, key string) error {
	const fc = "fallbackStore_Delete"

	if err := s.files.QueueDeletion(ctx, key); err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}
	kept, err := s.files.Delete(ctx, key)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}
	if kept || s.cloudSkipped() {
		return nil
	}

	cloudCtx, cancel := context.WithTimeout(ctx, cloudTimeout)
	defer cancel()
	if err := s.cloud.Delete(cloudCtx, key); err != nil {
		// A save drops several files: the next ones must not wait for the same timeout.
		if ctx.Err() == nil {
			s.setCloudFailed(true)
		}
		s.logger.WarnContext(ctx, "the cloud did not delete a file, trying again later", "fc", fc, "key", key, "error", err)

		return nil
	}

	if err := s.files.FinishDeletion(ctx, key); err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}

	return nil
}

// PresignPut signs a direct upload to the cloud.
func (s *Store) PresignPut(
	ctx context.Context,
	key string,
	contentType string,
	size int64,
	ttl time.Duration,
) (string, error) {
	return s.cloud.PresignPut(ctx, key, contentType, size, ttl)
}

// Inspect returns the size of the file and at most n of its leading bytes.
func (s *Store) Inspect(ctx context.Context, key string, n int) (int64, []byte, error) {
	const fc = "fallbackStore_Inspect"

	file, err := s.files.Get(ctx, key)
	switch {
	case errors.Is(err, errs.ErrObjectNotFound):
		return s.cloud.Inspect(ctx, key, n)
	case err != nil:
		return 0, nil, fmt.Errorf("%s: %w", fc, err)
	}

	return int64(len(file.Data)), file.Data[:min(n, len(file.Data))], nil
}

// Copy duplicates srcKey into dstKey; a file kept by the server is uploaded anew.
func (s *Store) Copy(ctx context.Context, srcKey string, dstKey string) (string, error) {
	const fc = "fallbackStore_Copy"

	file, err := s.files.Get(ctx, srcKey)
	switch {
	case errors.Is(err, errs.ErrObjectNotFound):
		return s.cloud.Copy(ctx, srcKey, dstKey)
	case err != nil:
		return "", fmt.Errorf("%s: %w", fc, err)
	}

	return s.Upload(ctx, dstKey, bytes.NewReader(file.Data), file.ContentType)
}

// Download reads the whole file; one longer than maxBytes is errs.ErrPayloadTooLarge.
func (s *Store) Download(ctx context.Context, key string, maxBytes int64) ([]byte, error) {
	const fc = "fallbackStore_Download"

	file, err := s.files.Get(ctx, key)
	switch {
	case errors.Is(err, errs.ErrObjectNotFound):
		return s.cloud.Download(ctx, key, maxBytes)
	case err != nil:
		return nil, fmt.Errorf("%s: %w", fc, err)
	case int64(len(file.Data)) > maxBytes:
		return nil, fmt.Errorf("%s: %w: %s exceeds %d bytes", fc, errs.ErrPayloadTooLarge, key, maxBytes)
	}

	return file.Data, nil
}

// Open returns a file kept by the server, or the cloud address of one that is not.
// Only published kinds of files are served; other keys are errs.ErrObjectNotFound.
func (s *Store) Open(ctx context.Context, key string) (*models.MediaFile, string, error) {
	const fc = "fallbackStore_Open"

	public := false
	for _, prefix := range publicPrefixes {
		public = public || strings.HasPrefix(key, prefix)
	}
	if !public || strings.Contains(key, "..") {
		return nil, "", fmt.Errorf("%s: %w", fc, errs.ErrObjectNotFound)
	}

	file, err := s.files.Get(ctx, key)
	switch {
	case errors.Is(err, errs.ErrObjectNotFound):
		return nil, s.cloudBaseURL + "/" + escapeKey(key), nil
	case err != nil:
		if ctx.Err() == nil {
			s.logger.ErrorContext(ctx, "failed to read a kept file", "fc", fc, "key", key, "error", err)
		}

		return nil, "", fmt.Errorf("%s: %w", fc, err)
	}

	return file, "", nil
}

// Run repeats Sync every interval until ctx is done.
func (s *Store) Run(ctx context.Context, interval time.Duration) {
	const fc = "fallbackStore_Run"

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		if err := s.Sync(ctx); err != nil && ctx.Err() == nil {
			s.logger.WarnContext(ctx, "failed to move kept files to the cloud", "fc", fc, "error", err)
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Sync removes unclaimed uploads older than a day, carries out the queued deletions and moves
// the kept files to the cloud under their keys. What fails stays for the next round.
func (s *Store) Sync(ctx context.Context) error {
	const fc = "fallbackStore_Sync"

	if _, err := s.files.DeletePending(ctx, time.Now().Add(-pendingTTL)); err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}

	deletions, err := s.files.ListDeletions(ctx, syncBatch)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}
	deleteErr := forEachKey(ctx, deletions, s.finishDeletion)

	kept, err := s.files.ListStored(ctx, syncBatch)
	if err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}
	if err := errors.Join(deleteErr, forEachKey(ctx, kept, s.move)); err != nil {
		return fmt.Errorf("%s: %w", fc, err)
	}

	return nil
}

// finishDeletion removes one queued key from the server and the cloud.
func (s *Store) finishDeletion(ctx context.Context, key string) error {
	// Finished since it was listed: a new file may have taken the key.
	if queued, err := s.files.DeletionQueued(ctx, key); err != nil || !queued {
		return err
	}
	if _, err := s.files.Delete(ctx, key); err != nil {
		return err
	}
	if err := s.cloud.Delete(ctx, key); err != nil {
		return err
	}

	return s.files.FinishDeletion(ctx, key)
}

// move uploads one kept file to the cloud and removes it from the server. A file the cloud
// rejects for its content is only logged: another round will not help it.
func (s *Store) move(ctx context.Context, key string) error {
	const fc = "fallbackStore_move"

	file, err := s.files.Get(ctx, key)
	switch {
	case errors.Is(err, errs.ErrObjectNotFound):
		return nil // Deleted since it was listed.
	case err != nil:
		return err
	}

	_, err = s.cloud.Upload(ctx, key, bytes.NewReader(file.Data), file.ContentType)
	switch {
	case isRejection(err):
		s.logger.ErrorContext(ctx, "the cloud rejected a kept file", "fc", fc, "key", key, "error", err)

		return nil
	case err != nil && !errors.Is(err, errs.ErrConflict):
		return err
	}
	// A kept key is unique, so a taken one is this file, moved by a round that was cut short.
	s.setCloudFailed(false)

	_, err = s.files.Delete(ctx, key)

	return err
}

// cloudSkipped reports that the cloud failed less than cloudSkip ago.
func (s *Store) cloudSkipped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return time.Now().Before(s.skipUntil)
}

// setCloudFailed starts the cloud skip after a failure or ends it after a success.
func (s *Store) setCloudFailed(failed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.skipUntil = time.Time{}
	if failed {
		s.skipUntil = time.Now().Add(cloudSkip)
	}
}

// isRejection reports a file the cloud refuses for its content, which is no outage.
func isRejection(err error) bool {
	return errors.Is(err, errs.ErrInvalidInput) || errors.Is(err, errs.ErrPayloadTooLarge)
}

// forEachKey runs do for every key, going on past failures until syncMaxFailures in a row.
func forEachKey(ctx context.Context, keys []string, do func(ctx context.Context, key string) error) error {
	var failures []error
	inRow := 0
	for _, key := range keys {
		keyCtx, cancel := context.WithTimeout(ctx, syncTimeout)
		err := do(keyCtx, key)
		cancel()
		if err == nil {
			inRow = 0

			continue
		}

		failures = append(failures, fmt.Errorf("%s: %w", key, err))
		if inRow++; inRow == syncMaxFailures || ctx.Err() != nil {
			break
		}
	}

	return errors.Join(failures...)
}

// keptKey adds a random part to the file name, so that it cannot meet another file in the
// cloud later; the name stays within the editor's limit. Pending keys are random already and
// are checked by their exact shape.
func keptKey(key string) string {
	if strings.HasPrefix(key, pendingPrefix) {
		return key
	}

	suffix := make([]byte, keySuffixBytes)
	_, _ = rand.Read(suffix) // crypto/rand.Read never fails; it aborts the program instead.
	ending := "-" + hex.EncodeToString(suffix)
	dir, file := path.Split(key)
	ext := path.Ext(file)
	name := []rune(strings.TrimSuffix(file, ext))
	name = name[:min(len(name), service.MaxFileNameLen-len(ending))]

	return dir + string(name) + ending + ext
}

// escapeKey escapes every path segment of key for use in a URL.
func escapeKey(key string) string {
	segments := strings.Split(key, "/")
	for i, segment := range segments {
		segments[i] = url.PathEscape(segment)
	}

	return strings.Join(segments, "/")
}
