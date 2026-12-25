package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/uuid"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/image/imgconverter"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- Covers: uploaded files, pasted links, R2 keys and cleanup ---
// Covers uploads, pasted URLs, R2 keys and orphan cleanup on failure.

func TestService_Create_CoverKeyUniquePerUpload(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/first.jpg"}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "cover.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], created.Slug, "jpg",
		"every upload must use a fresh unique key, never covers/<slug>.<ext>")
}

func TestService_CoverKeys_DifferAcrossUploads(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/rotated.jpg"}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "first.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}
	created, err := svc.Create(ctx, input)
	require.NoError(t, err)
	require.Len(t, storage.uploadKeys, 1)

	update := validInput()
	update.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "second.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}
	updated, err := svc.Update(ctx, created.Slug, update)
	require.NoError(t, err)
	require.NotNil(t, updated)
	require.Len(t, storage.uploadKeys, 2)

	assertCoverKey(t, storage.uploadKeys[0], created.Slug, "jpg")
	assertCoverKey(t, storage.uploadKeys[1], updated.Slug, "jpg")
	assert.NotEqual(t, storage.uploadKeys[0], storage.uploadKeys[1],
		"two uploads for the same article must produce different keys")
}

func TestService_Create_FetchedCoverKeyUniquePerUpload(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/fetched.jpg"}
	repo := testsupport.NewStubRepo()
	fetcher := &fakeFetcher{data: fetchTestPNG, mime: "image/png"}
	svc := newCoverTestServiceWithFetcher(repo, storage, fetcher)

	input := validInput()
	input.CoverURL = "https://pics.example/pasted-cover"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], created.Slug, "png",
		"a fetched pasted URL must be stored under a unique key")
	assert.Equal(t, fetchTestPNG, storage.uploadBody)
}

func TestService_Update_FailedRepoDeletesOnlyNewKey(t *testing.T) {
	const oldKey = "covers/cleanup-article-aaaaaaaa.jpg"
	storage := &fakeImageStorage{echoBase: coverTestPublicBaseURL}
	repo := testsupport.NewStubRepo()
	existing := seedCoverArticle(repo, "cleanup-article", coverTestPublicBaseURL+"/"+oldKey)
	svc := newCoverTestService(repo, storage)

	repo.UpdateErr = assert.AnError

	input := validInput()
	input.Title = "cleanup-article"
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "replacement.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	updated, err := svc.Update(context.Background(), existing.Slug, input)

	require.Error(t, err, "a failed repository update must fail the cover rotation")
	assert.Nil(t, updated)
	require.Len(t, storage.uploadKeys, 1, "the replacement cover must be uploaded before the update")
	newKey := storage.uploadKeys[0]
	assertCoverKey(t, newKey, existing.Slug, "jpg")
	require.Len(t, storage.deleteKeys, 1,
		"only the newly uploaded object may be cleaned up after a failed update")
	assert.Equal(t, newKey, storage.deleteKeys[0])
	assert.NotContains(t, storage.deleteKeys, oldKey,
		"the existing cover must never be deleted when the update fails")
	assert.Equal(t, coverTestPublicBaseURL+"/"+oldKey, repo.Items[existing.ID].Media.Cover.URL,
		"the stored article must keep its previous cover after a failed update")
}

func TestService_Update_SuccessDeletesOldOwnedKey(t *testing.T) {
	const oldKey = "covers/legacy-article-aaaaaaaa.jpg"
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/legacy-article-new.jpg"}
	repo := testsupport.NewStubRepo()
	existing := seedCoverArticle(repo, "legacy-article", coverTestPublicBaseURL+"/"+oldKey)
	svc := newCoverTestService(repo, storage)

	input := validInput()
	input.Title = "legacy-article"
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "replacement.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	updated, err := svc.Update(context.Background(), existing.Slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], existing.Slug, "jpg")
	assert.Equal(t, []string{oldKey}, storage.deleteKeys,
		"after a successful update the old owned cover must be deleted")
	assert.Equal(t, storage.uploadURL, updated.Media.Cover.URL)
}

func TestService_Create_CoverBytesMismatchFailsBeforeWrite(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		body     []byte
	}{
		{"png bytes named jpg", "x.jpg", fetchTestPNG},
		{"jpeg bytes named png", "x.png", fetchTestJPEG},
		{"plain text named png", "x.png", []byte("hello")},
		{"plain text named jpg", "x.jpg", []byte("hello")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/mismatch.jpg"}
			repo := testsupport.NewStubRepo()
			handler := &captureHandler{}
			svc := coverValidationService(repo, storage, handler)

			input := validInput()
			input.Cover = &CoverUpload{
				Body:        bytes.NewReader(tt.body),
				Filename:    tt.filename,
				ContentType: "image/jpeg",
				Size:        int64(len(tt.body)),
			}

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			var validationErr *errs.ValidationError
			require.True(t, errors.As(err, &validationErr),
				"a cover whose bytes do not match its extension must be a ValidationError, got %v", err)
			assert.Equal(t, "cover", validationErr.Field)
			assert.Zero(t, repo.CreateCalls, "a mismatched cover must be rejected before any repository write")
			assert.Empty(t, storage.uploadKeys, "a mismatched cover must never be uploaded")
			assert.Empty(t, repo.Items)
			assert.Zero(t, countErrorRecords(handler),
				"a cover validation failure must not emit an error-level log record")
		})
	}
}

func TestService_Update_CoverBytesMismatchFailsBeforeWrite(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/mismatch.jpg"}
	repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
	handler := &captureHandler{}
	svc := coverValidationService(repo.StubRepo, storage, handler)
	ctx := context.Background()

	existing, err := svc.Create(ctx, validInput())
	require.NoError(t, err)
	require.Zero(t, repo.updateCalls)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestPNG)),
		Filename:    "x.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestPNG)),
	}

	updated, err := svc.Update(ctx, existing.Slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	var validationErr *errs.ValidationError
	require.True(t, errors.As(err, &validationErr),
		"a cover whose bytes do not match its extension must be a ValidationError, got %v", err)
	assert.Equal(t, "cover", validationErr.Field)
	assert.Zero(t, repo.updateCalls, "a mismatched cover must be rejected before any repository write")
	assert.Empty(t, storage.uploadKeys, "a mismatched cover must never be uploaded")
	assert.Zero(t, countErrorRecords(handler),
		"a cover validation failure must not emit an error-level log record")
}

func TestService_Create_OversizedCoverFailsBeforeWrite(t *testing.T) {
	const oversized = (10 << 20) + 1

	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/huge.jpg"}
	repo := testsupport.NewStubRepo()
	handler := &captureHandler{}
	svc := coverValidationService(repo, storage, handler)

	body := make([]byte, oversized)
	copy(body, fetchTestJPEG)
	input := validInput()
	input.Cover = &CoverUpload{
		Body:        bytes.NewReader(body),
		Filename:    "huge.jpg",
		ContentType: "image/jpeg",
		Size:        oversized,
	}

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrPayloadTooLarge),
		"a cover larger than 10 MB must surface ErrPayloadTooLarge, got %v", err)
	assert.Zero(t, repo.CreateCalls, "an oversized cover must be rejected before any repository write")
	assert.Empty(t, storage.uploadKeys, "an oversized cover must never be uploaded")
	assert.Empty(t, repo.Items)
	assert.Zero(t, countErrorRecords(handler),
		"an oversized cover must not emit an error-level log record")
}

func TestService_Update_OversizedCoverFailsBeforeWrite(t *testing.T) {
	const oversized = (10 << 20) + 1

	storage := &fakeImageStorage{}
	repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
	handler := &captureHandler{}
	svc := coverValidationService(repo.StubRepo, storage, handler)
	ctx := context.Background()

	existing, err := svc.Create(ctx, validInput())
	require.NoError(t, err)
	require.Zero(t, repo.updateCalls)

	body := make([]byte, oversized)
	copy(body, fetchTestPNG)
	input := validInput()
	input.Cover = &CoverUpload{
		Body:        bytes.NewReader(body),
		Filename:    "huge.png",
		ContentType: "image/png",
		Size:        oversized,
	}

	updated, err := svc.Update(ctx, existing.Slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrPayloadTooLarge),
		"a cover larger than 10 MB must surface ErrPayloadTooLarge, got %v", err)
	assert.Zero(t, repo.updateCalls, "an oversized cover must be rejected before any repository write")
	assert.Empty(t, storage.uploadKeys, "an oversized cover must never be uploaded")
	assert.Zero(t, countErrorRecords(handler),
		"an oversized cover must not emit an error-level log record")
}

func TestService_Create_UploadFailureRemovesRowAndFails(t *testing.T) {
	storage := &fakeImageStorage{uploadErr: errors.New("r2 down")}
	repo := testsupport.NewStubRepo()
	handler := &captureHandler{}
	svc := coverValidationService(repo, storage, handler)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        bytes.NewReader(fetchTestJPEG),
		Filename:    "cover.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err, "an upload failure after the row was inserted must fail the create")
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"an upload failure must surface ErrServiceUnavailable, got %v", err)
	assert.Empty(t, repo.Items, "the created row must be removed when the upload fails")
}

func TestService_Create_CoverURLSaveFailureRemovesRowAndObject(t *testing.T) {
	storage := &fakeImageStorage{echoBase: coverTestPublicBaseURL}
	inner := testsupport.NewStubRepo()
	handler := &captureHandler{}
	svc := coverValidationService(inner, storage, handler)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        bytes.NewReader(fetchTestJPEG),
		Filename:    "cover.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}
	inner.UpdateErr = errors.New("database is down")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err, "a failed cover URL save must fail the create")
	assert.Nil(t, created)
	require.Len(t, storage.uploadKeys, 1, "the cover upload must be attempted once")
	assert.Equal(t, storage.uploadKeys, storage.deleteKeys,
		"the uploaded object must be deleted when saving its URL fails")
	assert.Empty(t, inner.Items, "the created row must be removed when saving its URL fails")
}

func TestService_Create_UploadsCoverByRequestedSlug(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: "https://cdn.example.com/covers/uploaded.jpg"}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)

	input := validInput()
	input.Slug = "kit-na-oblozhtsi"
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "Cat.JPG",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	assert.Equal(t, "kit-na-oblozhtsi", created.Slug)
	assert.Equal(t, 1, repo.CreateCalls)
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], "kit-na-oblozhtsi", "jpg",
		"the cover key must use the requested slug, a unique suffix and a lowercased extension")
	assert.Equal(t, "image/jpeg", storage.uploadTypes[0])
	assert.Equal(t, fetchTestJPEG, storage.uploadBody, "the upload must receive the cover body")
	assert.Equal(t, storage.uploadURL, created.Media.Cover.URL)
	assert.Equal(t, storage.uploadURL, repo.Items[created.ID].Media.Cover.URL,
		"the uploaded cover URL must be persisted on the article")
}

func TestService_Create_InvalidCoverExtFails(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        strings.NewReader("payload"),
		Filename:    "evil.exe",
		ContentType: "image/jpeg",
		Size:        int64(len("payload")),
	}

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Zero(t, repo.CreateCalls,
		"an invalid cover extension must be rejected before any repository write")
	assert.Empty(t, storage.uploadKeys)
}

func TestService_Update_NewCoverReplacesOldKey(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/old-news.webp"}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	seed := validInput()
	seed.Title = "old-news"
	seed.CoverURL = coverTestPublicBaseURL + "/covers/old-news.png"
	existing := seedCoverArticle(repo, "old-news", seed.CoverURL)

	update := seed
	update.Cover = &CoverUpload{
		Body:        strings.NewReader(string(coverTestWEBP)),
		Filename:    "new.webp",
		ContentType: "image/webp",
		Size:        int64(len(coverTestWEBP)),
	}

	updated, err := svc.Update(ctx, existing.Slug, update)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], "old-news", "webp")
	assert.Equal(t, storage.uploadURL, updated.Media.Cover.URL)
	assert.Equal(t, storage.uploadURL, repo.Items[updated.ID].Media.Cover.URL,
		"the new cover URL must be persisted")
	assert.Equal(t, []string{"covers/old-news.png"}, storage.deleteKeys,
		"the replaced cover must be removed from our bucket")
}

func TestService_Delete_RemovesCoverBestEffort(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	created := seedCoverArticle(repo.StubRepo, "article", coverTestPublicBaseURL+"/covers/pic.jpg")

	storage.deleteErr = errors.New("storage is down")

	err := svc.Delete(ctx, created.Slug)

	require.NoError(t, err, "a cover cleanup failure must not fail the article deletion")
	assert.Equal(t, 1, repo.deleteCalls, "the article must be deleted from the repository")
	assert.Equal(t, []string{"covers/pic.jpg"}, storage.deleteKeys)
	assert.NotContains(t, repo.Items, created.ID)
}

func TestService_Delete_ExternalURLSkipped(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	seed := validInput()
	seed.CoverURL = "https://other.example/pic.jpg"
	created, err := svc.Create(ctx, seed)
	require.NoError(t, err)

	err = svc.Delete(ctx, created.Slug)

	require.NoError(t, err)
	assert.Empty(t, storage.deleteKeys,
		"a cover outside our bucket must not be deleted")
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, created.ID)
}

func TestService_Create_UploadFailureRemovesRow(t *testing.T) {
	storage := &fakeImageStorage{uploadErr: errors.New("storage is down")}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newCoverTestService(repo, storage)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "cover.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err, "a failed cover upload must fail the create after the row was inserted")
	assert.Nil(t, created, "no article may be returned without its cover")
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a failed cover upload must surface ErrServiceUnavailable, got %v", err)
	require.Len(t, repo.createIDs, 1, "the row must have been inserted before the upload")
	assert.Equal(t, 1, repo.deleteCalls, "the inserted row must be removed")
	assert.Empty(t, repo.Items, "no orphan row may survive a failed cover upload")
	require.Len(t, storage.uploadKeys, 1, "the cover upload must be attempted once")
	assertCoverKey(t, storage.uploadKeys[0], slugify(input.Title), "jpg")
}

func TestService_Create_URLSaveFailureRemovesRowAndObject(t *testing.T) {
	storage := &fakeImageStorage{echoBase: coverTestPublicBaseURL}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newCoverTestService(repo, storage)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestJPEG)),
		Filename:    "cover.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	repo.UpdateErr = errors.New("database is down")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err, "a failed cover URL save must fail the create")
	assert.Nil(t, created, "no article may be returned when its cover URL was not saved")
	require.Len(t, repo.createIDs, 1, "the row must have been inserted before the upload")
	require.Len(t, storage.uploadKeys, 1)
	uploadedKey := storage.uploadKeys[0]
	assertCoverKey(t, uploadedKey, slugify(input.Title), "jpg")
	assert.Equal(t, []string{uploadedKey}, storage.deleteKeys,
		"the object uploaded for the failed URL save must be deleted")
	assert.Equal(t, 1, repo.deleteCalls, "the inserted row must be removed")
	assert.Empty(t, repo.Items, "no orphan row may survive a failed cover URL save")
}

func TestService_Update_UploadFailureWritesNothing(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	existing, err := svc.Create(ctx, validInput())
	require.NoError(t, err)
	require.Zero(t, repo.updateCalls, "creating without a cover must not update")

	storage.uploadErr = errors.New("storage is down")

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestPNG)),
		Filename:    "cover.png",
		ContentType: "image/png",
		Size:        int64(len(fetchTestPNG)),
	}

	updated, err := svc.Update(ctx, existing.Slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.Zero(t, repo.updateCalls,
		"a failed upload must abort the update before the repository is written")
}

func TestService_Update_RepoFailureCleansObject(t *testing.T) {
	storage := &fakeImageStorage{echoBase: coverTestPublicBaseURL}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	seed := validInput()
	seed.Title = "cleanup-article"
	seed.CoverURL = coverTestPublicBaseURL + "/covers/cleanup-article.webp"
	existing := seedCoverArticle(repo, "cleanup-article", seed.CoverURL)

	repo.UpdateErr = errors.New("database is down")

	input := seed
	input.Cover = &CoverUpload{
		Body:        strings.NewReader(string(fetchTestPNG)),
		Filename:    "new.png",
		ContentType: "image/png",
		Size:        int64(len(fetchTestPNG)),
	}

	updated, err := svc.Update(ctx, existing.Slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	require.Len(t, storage.uploadKeys, 1, "the replacement cover must be uploaded before the update")
	assertCoverKey(t, storage.uploadKeys[0], "cleanup-article", "png")
	require.Len(t, storage.deleteKeys, 1,
		"only the object uploaded for the failed update may be cleaned up")
	assertCoverKey(t, storage.deleteKeys[0], "cleanup-article", "png")
	assert.Equal(t, storage.uploadKeys[0], storage.deleteKeys[0],
		"only the freshly uploaded object is cleaned up")
	for _, key := range storage.deleteKeys {
		assert.NotContains(t, key, "cleanup-article.webp",
			"the existing cover must survive a failed update")
	}
	assert.Equal(t, existing.Media.Cover.URL, repo.Items[existing.ID].Media.Cover.URL,
		"the stored article must keep its previous cover after a failed update")
}

func TestService_Update_PreservesImageURLWithoutCover(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	existing := seedCoverArticle(repo, "legacy-cover", coverTestPublicBaseURL+"/covers/legacy-cover.png")

	input := validInput()
	input.Title = "legacy-cover"
	input.CoverURL = ""

	updated, err := svc.Update(ctx, existing.Slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, existing.Media.Cover.URL, updated.Media.Cover.URL,
		"an update without a new cover must keep the existing image URL")
	assert.Empty(t, storage.uploadKeys, "no cover upload may happen without a cover")
	assert.Empty(t, storage.deleteKeys, "an untouched cover must not be deleted")
}

func TestService_Create_FetchesExternalURLToR2(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/fetched.jpg"}
	repo := testsupport.NewStubRepo()
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	svc := newCoverTestServiceWithFetcher(repo, storage, fetcher)

	input := validInput()
	input.CoverURL = "https://pics.example/image"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, fetcher.calls, 1, "the external cover must be fetched exactly once")
	assert.Equal(t, "https://pics.example/image", fetcher.calls[0])
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], slugify(input.Title), "jpg",
		"the fetched JPEG must be stored under the slug-derived key")
	assert.Equal(t, fetchTestJPEG, storage.uploadBody, "the fetched bytes must be uploaded")
	assert.Equal(t, storage.uploadURL, created.Media.Cover.URL,
		"the external URL must be replaced by the stored object URL")
	assert.Equal(t, storage.uploadURL, repo.Items[created.ID].Media.Cover.URL,
		"the stored cover URL must be persisted on the article")
}

func TestService_Create_FetchFailureWritesNothing(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := testsupport.NewStubRepo()
	fetcher := &fakeFetcher{err: errors.New("fetch failed")}
	svc := newCoverTestServiceWithFetcher(repo, storage, fetcher)

	input := validInput()
	input.CoverURL = "https://pics.example/image"

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.Zero(t, repo.CreateCalls,
		"a failed fetch must abort before any repository write")
	assert.Empty(t, storage.uploadKeys)
}

func TestService_Create_OwnURLNotRefetched(t *testing.T) {
	storage := &fakeImageStorage{echoBase: coverTestPublicBaseURL}
	files := &fakeMediaStorage{downloadData: fetchTestJPEG}
	repo := testsupport.NewStubRepo()
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	svc := newImageTestService(repo, files, storage, fetcher)

	ownedURL := coverTestPublicBaseURL + "/covers/x.jpg"
	input := validInput()
	input.CoverURL = ownedURL

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	assert.Empty(t, fetcher.calls, "a URL under our own bucket must not be refetched")
	assert.Equal(t, []string{"covers/x.jpg"}, files.downloadKeys, "our own file is read from the storage")
	require.Len(t, storage.uploadKeys, 1, "the article gets its own copy")
	assert.Equal(t, coverTestPublicBaseURL+"/"+storage.uploadKeys[0], created.Media.Cover.URL)
}

func TestService_Create_LegacyHotlinkWithoutFetcher(t *testing.T) {
	svc, repo := newTestService()

	input := validInput()
	input.CoverURL = "https://pics.example/image"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	assert.Equal(t, "https://pics.example/image", created.Media.Cover.URL,
		"without a fetcher an external URL must be stored as-is")
	assert.Equal(t, 1, repo.CreateCalls)
}

func TestService_Update_PastedURLReplacesCover(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/old-news.png"}
	repo := testsupport.NewStubRepo()
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	seed := validInput()
	seed.Title = "old-news"
	seed.CoverURL = coverTestPublicBaseURL + "/covers/old.jpg"
	existing := seedCoverArticle(repo, "old-news", seed.CoverURL)

	fetcher := &fakeFetcher{data: fetchTestPNG, mime: "image/png"}
	svc = newCoverTestServiceWithFetcher(repo, storage, fetcher)

	update := seed
	update.CoverURL = "https://pics.example/new-cover"
	updated, err := svc.Update(ctx, existing.Slug, update)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.Len(t, fetcher.calls, 1)
	assert.Equal(t, "https://pics.example/new-cover", fetcher.calls[0])
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], "old-news", "png",
		"the pasted PNG must be stored under the article slug")
	assert.Equal(t, storage.uploadURL, updated.Media.Cover.URL,
		"the pasted URL must be replaced by the stored object URL")
	assert.Equal(t, []string{"covers/old.jpg"}, storage.deleteKeys,
		"the replaced cover must be removed from our bucket")
}

func TestService_Create_UnsupportedFetchedTypeFails(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := testsupport.NewStubRepo()
	fetcher := &fakeFetcher{data: fetchTestTIFF, mime: "image/tiff"}
	svc := newCoverTestServiceWithFetcher(repo, storage, fetcher)

	input := validInput()
	input.CoverURL = "https://pics.example/image"

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Zero(t, repo.CreateCalls,
		"an unsupported fetched image type must be rejected before any repository write")
	assert.Empty(t, storage.uploadKeys)
}

func TestService_Delete_NonCoversURLSkipped(t *testing.T) {
	storage := &fakeImageStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newCoverTestService(repo, storage)
	ctx := context.Background()

	seed := validInput()
	seed.CoverURL = coverTestPublicBaseURL + "/static/logo.png"
	created, err := svc.Create(ctx, seed)
	require.NoError(t, err)

	err = svc.Delete(ctx, created.Slug)

	require.NoError(t, err)
	assert.Empty(t, storage.deleteKeys,
		"a shared asset on our host must not be deleted")
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, created.ID)
}

func TestService_Update_SameExternalURLSkipsFetch(t *testing.T) {
	tests := []struct {
		name     string
		fetchErr error
	}{
		{"fetcher healthy", nil},
		{"fetcher fails with 403", errors.New("403 Forbidden")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/should-not-upload.jpg"}
			repo := testsupport.NewStubRepo()
			ctx := context.Background()

			externalURL := "https://thumb.wikimedia.org/wikipedia/commons/thumb/cover.jpg"
			seedSvc := newCoverTestService(repo, storage)
			seed := validInput()
			seed.CoverURL = externalURL
			existing, err := seedSvc.Create(ctx, seed)
			require.NoError(t, err)
			require.Equal(t, externalURL, existing.Media.Cover.URL,
				"seeding without a fetcher must keep the external URL as-is")
			require.Empty(t, storage.uploadKeys, "seeding without a cover must not upload")

			fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg", err: tt.fetchErr}
			svc := newCoverTestServiceWithFetcher(repo, storage, fetcher)

			update := seed
			updated, err := svc.Update(ctx, existing.Slug, update)

			require.NoError(t, err,
				"resaving an article with an unchanged external cover must succeed even when the remote host fails")
			require.NotNil(t, updated)
			assert.Equal(t, externalURL, updated.Media.Cover.URL,
				"the unchanged external cover must be kept as-is")
			assert.Equal(t, externalURL, repo.Items[updated.ID].Media.Cover.URL,
				"the stored article must keep its external cover")
			assert.Empty(t, fetcher.calls,
				"an unchanged external cover must not be refetched")
			assert.Empty(t, storage.uploadKeys,
				"an unchanged external cover must not be uploaded")
			assert.Empty(t, storage.deleteKeys,
				"an unchanged external cover must not trigger any deletion")
		})
	}
}

func TestService_Update_NewExternalURLFetchesCover(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/new-cover.png"}
	repo := testsupport.NewStubRepo()
	ctx := context.Background()

	oldExternalURL := "https://thumb.wikimedia.org/wikipedia/commons/thumb/old-cover.jpg"
	seedSvc := newCoverTestService(repo, storage)
	seed := validInput()
	seed.CoverURL = oldExternalURL
	existing, err := seedSvc.Create(ctx, seed)
	require.NoError(t, err)
	require.Equal(t, oldExternalURL, existing.Media.Cover.URL,
		"seeding without a fetcher must keep the external URL as-is")
	require.Empty(t, storage.uploadKeys, "seeding without a cover must not upload")

	fetcher := &fakeFetcher{data: fetchTestPNG, mime: "image/png"}
	svc := newCoverTestServiceWithFetcher(repo, storage, fetcher)

	newExternalURL := "https://pics.example/new-cover"
	update := seed
	update.CoverURL = newExternalURL
	updated, err := svc.Update(ctx, existing.Slug, update)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.Len(t, fetcher.calls, 1, "a changed external cover must be fetched exactly once")
	assert.Equal(t, newExternalURL, fetcher.calls[0])
	require.Len(t, storage.uploadKeys, 1, "a changed external cover must be uploaded")
	assertCoverKey(t, storage.uploadKeys[0], existing.Slug, "png",
		"the fetched PNG must be stored under the article slug")
	assert.Equal(t, storage.uploadURL, updated.Media.Cover.URL,
		"the new external URL must be replaced by the stored object URL")
	assert.Equal(t, storage.uploadURL, repo.Items[updated.ID].Media.Cover.URL,
		"the stored cover URL must be persisted on the article")
}

// Without cover storage a valid upload has nowhere to go: Create must fail
// with ErrServiceUnavailable before any row is written.
func TestService_Create_NilStorageWithCoverFailsUnavailable(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        bytes.NewReader(fetchTestJPEG),
		Filename:    "x.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a cover with nil storage must surface ErrServiceUnavailable, got %v", err)
	assert.Zero(t, repo.CreateCalls, "no row may be written when cover storage is not configured")
	assert.Empty(t, repo.Items)
}

// Without cover storage a rotation has nowhere to go: Update must fail with
// ErrServiceUnavailable before the repository is written.
func TestService_Update_NilStorageWithCoverFailsUnavailable(t *testing.T) {
	repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
	plain := newsServiceOver(repo.StubRepo, slog.New(&captureHandler{}), nil, nil, "", nil, nil, nil, nil)

	seed, err := plain.Create(context.Background(), validInput())
	require.NoError(t, err)
	require.Zero(t, repo.updateCalls)

	svc := newsServiceOver(repo.StubRepo, slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        bytes.NewReader(fetchTestJPEG),
		Filename:    "x.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(fetchTestJPEG)),
	}

	updated, err := svc.Update(context.Background(), seed.Slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a cover with nil storage must surface ErrServiceUnavailable, got %v", err)
	assert.Zero(t, repo.updateCalls, "no row may be updated when cover storage is not configured")
}

// --- Video: presign, pending uploads, embed links, update/delete cleanup ---
// Video presigns, pending keys, embeds and cleanup on update and delete.

func TestVideo_Constants(t *testing.T) {
	assert.Equal(t, 500<<20, MaxVideoBytes, "MaxVideoBytes must cap one video at 500 MB")
	assert.Equal(t, 15*time.Minute, VideoUploadTTL, "VideoUploadTTL must keep presigned PUTs alive for 15 minutes")
}

func TestVideo_Presign_AcceptsMP4AndWebM(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		ext         string
	}{
		{"mp4", "video/mp4", "mp4"},
		{"webm", "video/webm", "webm"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{presignURL: "https://r2.example/upload?sig=1"}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)

			before := time.Now()
			upload, err := svc.media.PresignVideoUpload(context.Background(), UploadRequest{
				ContentType: tt.contentType,
				Size:        1024,
			})

			require.NoError(t, err)
			require.NotNil(t, upload)
			assert.Equal(t, "https://r2.example/upload?sig=1", upload.UploadURL,
				"the upload URL must be what storage returned")
			assert.Regexp(t, regexp.MustCompile(`^pending/videos/[0-9a-f]{32}\.`+tt.ext+`$`), upload.Key,
				"the key must be pending/videos/<32 hex>.<ext from type>")
			require.Len(t, storage.presignKeys, 1)
			assert.Equal(t, upload.Key, storage.presignKeys[0])
			assert.Equal(t, []string{tt.contentType}, storage.presignType)
			assert.Equal(t, []int64{1024}, storage.presignSize)
			require.Len(t, storage.presignTTL, 1)
			assert.Equal(t, VideoUploadTTL, storage.presignTTL[0],
				"storage must receive the 15 minute TTL")
			assert.WithinDuration(t, before.Add(VideoUploadTTL), upload.ExpiresAt, 2*time.Minute,
				"ExpiresAt must be now plus 15 minutes")
			assert.Empty(t, repo.Items)
		})
	}
}

func TestVideo_Presign_RejectsTypeAndSize(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		size        int64
	}{
		{"quicktime", "video/quicktime", 1024},
		{"png image", "image/png", 1024},
		{"empty type", "", 1024},
		{"json", "application/json", 1024},
		{"zero size", "video/mp4", 0},
		{"negative size", "video/webm", -1},
		{"over limit", "video/mp4", int64(MaxVideoBytes) + 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{presignURL: "https://r2.example/upload"}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)

			upload, err := svc.media.PresignVideoUpload(context.Background(), UploadRequest{
				ContentType: tt.contentType,
				Size:        tt.size,
			})

			require.Error(t, err)
			assert.Nil(t, upload)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, storage.presignKeys, "invalid input must not reach storage")
			assert.Empty(t, repo.Items)
		})
	}
}

func TestVideo_Presign_AtMaxSizeOk(t *testing.T) {
	storage := &fakeMediaStorage{presignURL: "https://r2.example/upload"}
	svc := newVideoTestService(testsupport.NewStubRepo(), storage)

	upload, err := svc.media.PresignVideoUpload(context.Background(), UploadRequest{
		ContentType: "video/mp4",
		Size:        int64(MaxVideoBytes),
	})

	require.NoError(t, err)
	require.NotNil(t, upload)
	assert.Regexp(t, regexp.MustCompile(`^pending/videos/[0-9a-f]{32}\.mp4$`), upload.Key)
}

func TestVideo_Presign_StorageErrorUnavailable(t *testing.T) {
	storage := &fakeMediaStorage{presignErr: errors.New("r2 is down")}
	svc := newVideoTestService(testsupport.NewStubRepo(), storage)

	upload, err := svc.media.PresignVideoUpload(context.Background(), UploadRequest{
		ContentType: "video/mp4",
		Size:        1024,
	})

	require.Error(t, err)
	assert.Nil(t, upload)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a storage outage must surface ErrServiceUnavailable, got %v", err)
}

func TestVideo_Presign_NoStorageUnavailable(t *testing.T) {
	svc := newsServiceOver(testsupport.NewStubRepo(), slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)

	upload, err := svc.media.PresignVideoUpload(context.Background(), UploadRequest{
		ContentType: "video/mp4",
		Size:        1024,
	})

	require.Error(t, err)
	assert.Nil(t, upload)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a missing video storage must surface ErrServiceUnavailable, got %v", err)
}

func TestVideo_Embed_NormalizesYouTubeAndVimeo(t *testing.T) {
	const ytID = "dQw4w9WgXcQ"
	ytCanonical := "https://www.youtube-nocookie.com/embed/" + ytID
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"watch", "https://www.youtube.com/watch?v=" + ytID, ytCanonical},
		{"watch extra params", "https://www.youtube.com/watch?v=" + ytID + "&list=PL123&t=10s", ytCanonical},
		{"watch http www", "http://www.youtube.com/watch?v=" + ytID, ytCanonical},
		{"watch mobile host", "https://m.youtube.com/watch?v=" + ytID, ytCanonical},
		{"watch bare host", "https://youtube.com/watch?v=" + ytID, ytCanonical},
		{"short link", "https://youtu.be/" + ytID, ytCanonical},
		{"shorts", "https://www.youtube.com/shorts/" + ytID, ytCanonical},
		{"embed", "https://www.youtube.com/embed/" + ytID, ytCanonical},
		{"nocookie", "https://www.youtube-nocookie.com/embed/" + ytID, ytCanonical},
		{"vimeo", "https://vimeo.com/123456789", "https://player.vimeo.com/video/123456789"},
		{"vimeo player", "https://player.vimeo.com/video/123456", "https://player.vimeo.com/video/123456"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)

			input := validInput()
			input.VideoURL = tt.raw

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			require.NotNil(t, created)
			require.NotNil(t, created.Media.Video, "an embed link must attach a video")
			assert.Equal(t, models.VideoKindEmbed, created.Media.Video.Kind)
			assert.Equal(t, tt.want, created.Media.Video.URL, "the embed URL must be canonical")
			assert.Equal(t, tt.want, repo.Items[created.ID].Media.Video.URL,
				"the canonical embed URL must be persisted")
			assert.Empty(t, storage.inspectKeys, "an embed needs no video storage")
			assert.Empty(t, storage.copySrc)
			assert.Empty(t, storage.deleteKeys)
		})
	}
}

func TestVideo_Embed_RejectsInvalid(t *testing.T) {
	const ytID = "dQw4w9WgXcQ"
	tests := []struct {
		name string
		raw  string
	}{
		{"evil host", "https://evil.com/watch?v=" + ytID},
		{"lookalike host", "https://youtube.com.evil.com/watch?v=" + ytID},
		{"javascript", "javascript:alert(1)"},
		{"short id", "https://www.youtube.com/watch?v=short"},
		{"long id", "https://www.youtube.com/watch?v=toolongid123456789"},
		{"bad chars id", "https://www.youtube.com/watch?v=bad!!id!!!!!"},
		{"missing v param", "https://www.youtube.com/watch"},
		{"youtu short id", "https://youtu.be/short"},
		{"vimeo non-digit", "https://vimeo.com/abc123"},
		{"vimeo missing id", "https://vimeo.com/"},
		{"vimeo mixed id", "https://player.vimeo.com/video/12ab34"},
		{"non-url text", "just some text, not a url"},
		{"empty path youtube", "https://www.youtube.com/"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)

			input := validInput()
			input.VideoURL = tt.raw

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Zero(t, repo.CreateCalls, "an invalid embed must be rejected before any repository write")
			assert.Empty(t, repo.Items)
			assert.Empty(t, storage.inspectKeys)
		})
	}
}

func TestVideo_Embed_NeedsNoMediaStorage(t *testing.T) {
	svc := newsServiceOver(testsupport.NewStubRepo(), slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)

	input := validInput()
	input.VideoURL = "https://youtu.be/dQw4w9WgXcQ"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.NotNil(t, created.Media.Video)
	assert.Equal(t, models.VideoKindEmbed, created.Media.Video.Kind)
	assert.Equal(t, "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ", created.Media.Video.URL)
}

func TestVideo_Create_StorageURLWithoutCurrentInvalid(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{"other videos key", coverTestPublicBaseURL + "/videos/other-12345678.mp4"},
		{"covers key", coverTestPublicBaseURL + "/covers/x.jpg"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newVideoTestService(testsupport.NewStubRepo(), &fakeMediaStorage{})

			input := validInput()
			input.VideoURL = tt.raw

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
		})
	}
}

func TestVideo_Create_TextWithMarkerLinesSucceeds(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, &fakeMediaStorage{})

	input := validInput()
	input.Text = "a\n[video]\nb\n[video]\nc"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err, "the backend no longer interprets [video] lines in the text")
	require.NotNil(t, created)
	assert.Nil(t, created.Media.Video)
	require.Contains(t, repo.Items, created.ID)
	assert.Equal(t, "<p>a<br>[video]<br>b<br>[video]<br>c</p>", repo.Items[created.ID].Text,
		"marker lines stay literal text")
}

func TestVideo_Create_VideoKeyInvalidFormat(t *testing.T) {
	hex32 := "0123456789abcdef0123456789abcdef"
	tests := []struct {
		name string
		key  string
	}{
		{"wrong prefix", "videos/other/" + hex32 + ".mp4"},
		{"final location", "videos/some-slug-abcdef12.mp4"},
		{"old pending prefix", "videos/pending/" + hex32 + ".mp4"},
		{"short hex", "pending/videos/abc123.mp4"},
		{"31 hex", "pending/videos/" + strings.Repeat("a", 31) + ".mp4"},
		{"33 hex", "pending/videos/" + strings.Repeat("a", 33) + ".mp4"},
		{"traversal", "pending/videos/../evil.mp4"},
		{"mov ext", "pending/videos/" + hex32 + ".mov"},
		{"no ext", "pending/videos/" + hex32},
		{"upper ext", "pending/videos/" + hex32 + ".MP4"},
		{"upper hex", "pending/videos/" + strings.ToUpper(hex32) + ".mp4"},
		{"covers key", "covers/slug-abcdef12.mp4"},
		{"bare name", "evil.mp4"},
		{"empty", ""},
	}

	// Empty means no video, not an error: drop it from the invalid table.
	valid := tests[:len(tests)-1]

	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{
				inspectSize: 8,
				inspectHead: videoTestMP4Head(),
				copyURL:     coverTestPublicBaseURL + "/videos/x-abcdef12.mp4",
			}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)

			input := validInput()
			if tt.key != "" {
				input.VideoKey = tt.key
			} else {
				input.VideoKey = " "
			}

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, storage.inspectKeys, "an invalid key format must not reach storage")
			assert.Empty(t, storage.deleteKeys, "an invalid key format must delete nothing")
			assert.Empty(t, storage.copySrc)
			assert.Zero(t, repo.CreateCalls)
			assert.Empty(t, repo.Items)
		})
	}
}

func TestVideo_Create_VideoKeyInspectNotFound(t *testing.T) {
	storage := &fakeMediaStorage{inspectErr: errs.ErrObjectNotFound}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)

	input := validInput()
	input.VideoKey = videoTestPendingKey("mp4")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "a missing pending object must be invalid, got %v", err)
	assert.Equal(t, []string{videoTestPendingKey("mp4")}, storage.inspectKeys)
	assert.Empty(t, storage.deleteKeys, "a missing object must not be deleted")
	assert.Empty(t, storage.copySrc, "a missing object must not be copied")
	assert.Empty(t, repo.Items, "no row may survive a missing pending object")
}

func TestVideo_Create_VideoKeyOversized(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	storage := &fakeMediaStorage{
		inspectSize: int64(MaxVideoBytes) + 1,
		inspectHead: videoTestMP4Head(),
	}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)

	input := validInput()
	input.VideoKey = pending

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Equal(t, []string{pending}, storage.deleteKeys,
		"an oversized pending object must be deleted right away")
	assert.Empty(t, storage.copySrc)
	assert.Empty(t, repo.Items)
}

func TestVideo_Create_VideoKeyBadSignature(t *testing.T) {
	tests := []struct {
		name string
		key  string
		head []byte
	}{
		{"plain text as mp4", videoTestPendingKey("mp4"), []byte("hello world, not a video")},
		{"png as mp4", videoTestPendingKey("mp4"), []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}},
		{"webm bytes under mp4", videoTestPendingKey("mp4"), videoTestWebMHead()},
		{"mp4 bytes under webm", videoTestPendingKey("webm"), videoTestMP4Head()},
		{"short input", videoTestPendingKey("mp4"), []byte{0x00, 0x01}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{inspectSize: int64(len(tt.head)), inspectHead: tt.head}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)

			input := validInput()
			input.VideoKey = tt.key

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Equal(t, []string{tt.key}, storage.deleteKeys,
				"an invalid pending object must be deleted right away")
			assert.Empty(t, storage.copySrc, "bad content must not be copied")
			assert.Empty(t, repo.Items)
		})
	}
}

func TestVideo_Create_VideoKeyInspectErrorUnavailable(t *testing.T) {
	storage := &fakeMediaStorage{inspectErr: errors.New("r2 is down")}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)

	input := validInput()
	input.VideoKey = videoTestPendingKey("mp4")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a storage outage must surface ErrServiceUnavailable, got %v", err)
	assert.Empty(t, storage.deleteKeys, "a storage outage must delete nothing")
	assert.Empty(t, repo.Items)
}

func TestVideo_Create_VideoKeySuccess(t *testing.T) {
	tests := []struct {
		name string
		ext  string
		head func() []byte
	}{
		{"mp4", "mp4", videoTestMP4Head},
		{"webm", "webm", videoTestWebMHead},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pending := videoTestPendingKey(tt.ext)
			storage := &fakeMediaStorage{
				inspectSize: 12345,
				inspectHead: tt.head(),
			}
			storage.copyURL = coverTestPublicBaseURL + "/videos/final-abcdef12." + tt.ext
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)
			ctx := context.Background()

			input := validInput()
			input.VideoKey = pending

			created, err := svc.Create(ctx, input)

			require.NoError(t, err)
			require.NotNil(t, created)
			require.NotNil(t, created.Media.Video, "a valid pending object must attach a file video")
			assert.Equal(t, models.VideoKindFile, created.Media.Video.Kind)
			assert.Equal(t, storage.copyURL, created.Media.Video.URL)
			assert.Equal(t, storage.copyURL, repo.Items[created.ID].Media.Video.URL,
				"the copied video URL must be persisted")
			require.Len(t, storage.inspectKeys, 1)
			assert.Equal(t, pending, storage.inspectKeys[0])
			require.Len(t, storage.inspectN, 1)
			assert.Equal(t, 512, storage.inspectN[0], "Inspect must read the first 512 bytes")
			require.Len(t, storage.copySrc, 1)
			assert.Equal(t, pending, storage.copySrc[0])
			require.Len(t, storage.copyDst, 1)
			assertVideoDstKey(t, storage.copyDst[0], created.Slug, tt.ext,
				"the copy destination must be videos/<slug>-<8 hex>.<ext>")
			assert.Contains(t, storage.deleteKeys, pending,
				"the pending object must be deleted afterwards")
		})
	}
}

func TestVideo_Create_VideoKeyCopyErrorRemovesRow(t *testing.T) {
	storage := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: videoTestMP4Head(),
		copyErr:     errors.New("copy failed"),
	}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newVideoTestService(repo, storage)

	input := validInput()
	input.VideoKey = videoTestPendingKey("mp4")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a copy failure must surface ErrServiceUnavailable, got %v", err)
	require.Len(t, repo.createIDs, 1, "the row must have been inserted before the copy")
	assert.Equal(t, 1, repo.deleteCalls, "the half-created row must be removed")
	assert.Empty(t, repo.Items)
}

func TestVideo_Create_VideoKeySaveFailureCleansCopy(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	storage := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: videoTestMP4Head(),
	}
	storage.echoBase = coverTestPublicBaseURL
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	repo.UpdateErr = errors.New("database is down")
	svc := newVideoTestService(repo, storage)

	input := validInput()
	input.VideoKey = pending

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err, "a failed video URL save must fail the create")
	assert.Nil(t, created)
	require.Len(t, storage.copyDst, 1, "the pending object must have been copied before the save")
	assert.Contains(t, storage.deleteKeys, storage.copyDst[0],
		"the new copy must be deleted when saving its URL fails")
	assert.NotContains(t, storage.deleteKeys, pending,
		"the pending object must stay so the editor can retry")
	assert.Equal(t, 1, repo.deleteCalls, "the inserted row must be removed")
	assert.Empty(t, repo.Items)
}

func TestVideo_Create_VideoKeyWinsOverURL(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	storage := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: videoTestMP4Head(),
		copyURL:     coverTestPublicBaseURL + "/videos/winner-abcdef12.mp4",
	}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)

	input := validInput()
	input.VideoKey = pending
	input.VideoURL = "https://youtu.be/dQw4w9WgXcQ"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.NotNil(t, created.Media.Video)
	assert.Equal(t, models.VideoKindFile, created.Media.Video.Kind, "VideoKey must win over VideoURL")
	assert.Equal(t, storage.copyURL, created.Media.Video.URL)
}

func TestVideo_Create_VideoKeyNoStorageUnavailable(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)

	input := validInput()
	input.VideoKey = videoTestPendingKey("mp4")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a video key with no video storage must surface ErrServiceUnavailable, got %v", err)
	assert.Zero(t, repo.CreateCalls, "no row may be written without video storage")
	assert.Empty(t, repo.Items)
}

func TestVideo_Update_KeepCurrentFileURL(t *testing.T) {
	storage := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	currentURL := coverTestPublicBaseURL + "/videos/" + slug + "-abcdef12.mp4"
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: currentURL})

	input := validInput()
	input.VideoURL = currentURL

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.NotNil(t, updated.Media.Video)
	assert.Equal(t, models.VideoKindFile, updated.Media.Video.Kind)
	assert.Equal(t, currentURL, updated.Media.Video.URL, "the current file video must be kept")
	assert.Empty(t, storage.inspectKeys, "keeping the video must not touch storage")
	assert.Empty(t, storage.copySrc)
	assert.Empty(t, storage.deleteKeys, "keeping the video must delete nothing")
}

func TestVideo_Update_ReplaceWithVideoKey(t *testing.T) {
	storage := &fakeMediaStorage{
		inspectSize: 200,
		inspectHead: videoTestMP4Head(),
		echoBase:    coverTestPublicBaseURL,
	}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})
	pending := videoTestPendingKey("mp4")

	input := validInput()
	input.VideoKey = pending

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.NotNil(t, updated.Media.Video)
	assert.Equal(t, models.VideoKindFile, updated.Media.Video.Kind)
	require.Len(t, storage.copySrc, 1)
	assert.Equal(t, coverTestPublicBaseURL+"/"+storage.copyDst[0], updated.Media.Video.URL)
	assert.Equal(t, pending, storage.copySrc[0])
	assertVideoDstKey(t, storage.copyDst[0], slug, "mp4")
	assert.Contains(t, storage.deleteKeys, pending, "the pending object must be deleted")
	assert.Contains(t, storage.deleteKeys, oldKey, "the old file must be deleted after the save")
}

func TestVideo_Update_ReplaceWithEmbed(t *testing.T) {
	storage := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})

	input := validInput()
	input.VideoURL = "https://youtu.be/dQw4w9WgXcQ"

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.NotNil(t, updated.Media.Video)
	assert.Equal(t, models.VideoKindEmbed, updated.Media.Video.Kind)
	assert.Equal(t, "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ", updated.Media.Video.URL)
	assert.Equal(t, []string{oldKey}, storage.deleteKeys,
		"the previous owned file must be deleted after the save")
}

func TestVideo_Update_ClearWithEmpty(t *testing.T) {
	storage := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})

	input := validInput()

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Nil(t, updated.Media.Video, "empty video fields must clear the video")
	assert.Equal(t, []string{oldKey}, storage.deleteKeys)
}

func TestVideo_Update_RejectsForeignStorageURL(t *testing.T) {
	slug := "video-article"
	currentURL := coverTestPublicBaseURL + "/videos/" + slug + "-abcdef12.mp4"
	tests := []struct {
		name string
		raw  string
	}{
		{"other videos key", coverTestPublicBaseURL + "/videos/other-12345678.mp4"},
		{"same prefix different suffix", coverTestPublicBaseURL + "/videos/" + slug + "-00000000.mp4"},
		{"covers key", coverTestPublicBaseURL + "/covers/x.jpg"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)
			ctx := context.Background()

			seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: currentURL})

			input := validInput()
			input.VideoURL = tt.raw

			updated, err := svc.Update(ctx, slug, input)

			require.Error(t, err)
			assert.Nil(t, updated)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, storage.deleteKeys, "a rejected URL must delete nothing")
			stored := repo.Items[seededID(repo, slug)]
			require.NotNil(t, stored.Media.Video)
			assert.Equal(t, currentURL, stored.Media.Video.URL, "the stored video must stay untouched")
		})
	}
}

func TestVideo_Update_SaveFailureKeepsOld(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	storage := &fakeMediaStorage{
		inspectSize: 200,
		inspectHead: videoTestMP4Head(),
		echoBase:    coverTestPublicBaseURL,
	}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})
	repo.UpdateErr = errors.New("database is down")

	input := validInput()
	input.VideoKey = pending

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	require.Len(t, storage.copyDst, 1, "the new copy must have been written before the save")
	assert.Contains(t, storage.deleteKeys, storage.copyDst[0], "the new copy must be deleted")
	assert.NotContains(t, storage.deleteKeys, oldKey, "the old file must survive a failed update")
	id := seededID(repo, slug)
	assert.Equal(t, oldURL, repo.Items[id].Media.Video.URL)
}

func TestVideo_Update_ClearEmbedNoStorageCall(t *testing.T) {
	storage := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "embed-article"
	seedVideoArticle(repo, slug, &models.Video{
		Kind: models.VideoKindEmbed,
		URL:  "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ",
	})

	input := validInput()

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Nil(t, updated.Media.Video, "empty fields must clear an embed video")
	assert.Empty(t, storage.deleteKeys, "clearing an embed must not touch storage")
}

func TestVideo_Delete_RemovesOwnedFile(t *testing.T) {
	storage := &fakeMediaStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	key := "videos/" + slug + "-abcdef12.mp4"
	seeded := seedVideoArticle(repo.StubRepo, slug, &models.Video{
		Kind: models.VideoKindFile,
		URL:  coverTestPublicBaseURL + "/" + key,
	})

	err := svc.Delete(ctx, seeded.Slug)

	require.NoError(t, err)
	assert.Equal(t, []string{key}, storage.deleteKeys)
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestVideo_Delete_StorageErrorStillSucceeds(t *testing.T) {
	storage := &fakeMediaStorage{deleteErr: errors.New("r2 is down")}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	key := "videos/" + slug + "-abcdef12.mp4"
	seeded := seedVideoArticle(repo.StubRepo, slug, &models.Video{
		Kind: models.VideoKindFile,
		URL:  coverTestPublicBaseURL + "/" + key,
	})

	err := svc.Delete(ctx, seeded.Slug)

	require.NoError(t, err, "a video cleanup failure must not fail the article deletion")
	assert.Equal(t, []string{key}, storage.deleteKeys)
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestVideo_Delete_EmbedNoStorageCall(t *testing.T) {
	storage := &fakeMediaStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	seeded := seedVideoArticle(repo.StubRepo, "embed-article", &models.Video{
		Kind: models.VideoKindEmbed,
		URL:  "https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ",
	})

	err := svc.Delete(ctx, seeded.Slug)

	require.NoError(t, err)
	assert.Empty(t, storage.deleteKeys, "deleting an embed video must not touch storage")
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestVideo_Update_VideoKeyCopyErrorKeepsOld(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	storage := &fakeMediaStorage{
		inspectSize: 200,
		inspectHead: videoTestMP4Head(),
		copyErr:     errors.New("copy failed"),
	}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})

	input := validInput()
	input.VideoKey = pending

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a copy failure must surface ErrServiceUnavailable, got %v", err)
	require.Len(t, storage.copySrc, 1, "the pending object must have been copied before the failure")
	assert.Equal(t, pending, storage.copySrc[0])
	assert.NotContains(t, storage.deleteKeys, oldKey, "the old file must survive a failed copy")
	assert.NotContains(t, storage.deleteKeys, pending, "a failed copy must delete nothing")
	id := seededID(repo, slug)
	require.NotNil(t, repo.Items[id])
	require.NotNil(t, repo.Items[id].Media.Video)
	assert.Equal(t, oldURL, repo.Items[id].Media.Video.URL, "the stored video must stay untouched")
}

func TestVideo_Delete_NoStorageWithFileVideoSucceeds(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)
	ctx := context.Background()

	slug := "video-article"
	key := "videos/" + slug + "-abcdef12.mp4"
	seeded := seedVideoArticle(repo, slug, &models.Video{
		Kind: models.VideoKindFile,
		URL:  coverTestPublicBaseURL + "/" + key,
	})

	var err error

	require.NotPanics(t, func() {
		err = svc.Delete(ctx, seeded.Slug)
	}, "deleting a file video without video storage must not panic")
	require.NoError(t, err)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestVideo_Update_VideoKeyInvalidFormatDeletesNothing(t *testing.T) {
	hex32 := "0123456789abcdef0123456789abcdef"
	tests := []struct {
		name string
		key  string
	}{
		{"wrong prefix", "videos/other/" + hex32 + ".mp4"},
		{"old pending prefix", "videos/pending/" + hex32 + ".mp4"},
		{"short hex", "pending/videos/abc123.mp4"},
		{"traversal", "pending/videos/../evil.mp4"},
		{"mov ext", "pending/videos/" + hex32 + ".mov"},
		{"upper ext", "pending/videos/" + hex32 + ".MP4"},
		{"bare name", "evil.mp4"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{
				inspectSize: 8,
				inspectHead: videoTestMP4Head(),
			}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)
			ctx := context.Background()

			slug := "video-article"
			oldKey := "videos/" + slug + "-abcdef12.mp4"
			oldURL := coverTestPublicBaseURL + "/" + oldKey
			seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})

			input := validInput()
			input.VideoKey = tt.key

			updated, err := svc.Update(ctx, slug, input)

			require.Error(t, err)
			assert.Nil(t, updated)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, storage.inspectKeys, "an invalid key format must not reach storage")
			assert.Empty(t, storage.deleteKeys, "an invalid key format must delete nothing")
			assert.Empty(t, storage.copySrc)
			stored := repo.Items[seededID(repo, slug)]
			require.NotNil(t, stored.Media.Video)
			assert.Equal(t, oldURL, stored.Media.Video.URL, "the stored video must stay untouched")
		})
	}
}

func TestVideo_Update_VideoKeyInspectNotFoundDeletesNothing(t *testing.T) {
	storage := &fakeMediaStorage{inspectErr: errs.ErrObjectNotFound}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})
	pending := videoTestPendingKey("mp4")

	input := validInput()
	input.VideoKey = pending

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "a missing pending object must be invalid, got %v", err)
	assert.Equal(t, []string{pending}, storage.inspectKeys)
	assert.Empty(t, storage.deleteKeys, "a missing object must not be deleted")
	assert.Empty(t, storage.copySrc, "a missing object must not be copied")
	stored := repo.Items[seededID(repo, slug)]
	require.NotNil(t, stored.Media.Video)
	assert.Equal(t, oldURL, stored.Media.Video.URL, "the stored video must stay untouched")
}

func TestVideo_Update_VideoKeyOversizedDeletesPending(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	storage := &fakeMediaStorage{
		inspectSize: int64(MaxVideoBytes) + 1,
		inspectHead: videoTestMP4Head(),
	}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})

	input := validInput()
	input.VideoKey = pending

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Equal(t, []string{pending}, storage.deleteKeys,
		"an oversized pending object must be deleted right away")
	assert.Empty(t, storage.copySrc)
	stored := repo.Items[seededID(repo, slug)]
	require.NotNil(t, stored.Media.Video)
	assert.Equal(t, oldURL, stored.Media.Video.URL, "the stored video must stay untouched")
}

func TestVideo_Update_VideoKeyBadSignatureDeletesPending(t *testing.T) {
	tests := []struct {
		name string
		key  string
		head []byte
	}{
		{"plain text as mp4", videoTestPendingKey("mp4"), []byte("hello world, not a video")},
		{"png as mp4", videoTestPendingKey("mp4"), []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}},
		{"webm bytes under mp4", videoTestPendingKey("mp4"), videoTestWebMHead()},
		{"mp4 bytes under webm", videoTestPendingKey("webm"), videoTestMP4Head()},
		{"short input", videoTestPendingKey("mp4"), []byte{0x00, 0x01}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{inspectSize: int64(len(tt.head)), inspectHead: tt.head}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)
			ctx := context.Background()

			slug := "video-article"
			oldKey := "videos/" + slug + "-abcdef12.mp4"
			oldURL := coverTestPublicBaseURL + "/" + oldKey
			seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})

			input := validInput()
			input.VideoKey = tt.key

			updated, err := svc.Update(ctx, slug, input)

			require.Error(t, err)
			assert.Nil(t, updated)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Equal(t, []string{tt.key}, storage.deleteKeys,
				"an invalid pending object must be deleted right away")
			assert.Empty(t, storage.copySrc, "bad content must not be copied")
			stored := repo.Items[seededID(repo, slug)]
			require.NotNil(t, stored.Media.Video)
			assert.Equal(t, oldURL, stored.Media.Video.URL, "the stored video must stay untouched")
		})
	}
}

func TestVideo_Update_VideoKeyInspectErrorDeletesNothing(t *testing.T) {
	storage := &fakeMediaStorage{inspectErr: errors.New("r2 is down")}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})
	pending := videoTestPendingKey("mp4")

	input := validInput()
	input.VideoKey = pending

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a storage outage must surface ErrServiceUnavailable, got %v", err)
	assert.Empty(t, storage.deleteKeys, "a storage outage must delete nothing")
	stored := repo.Items[seededID(repo, slug)]
	require.NotNil(t, stored.Media.Video)
	assert.Equal(t, oldURL, stored.Media.Video.URL, "the stored video must stay untouched")
}

func TestVideo_Create_VideoKeyValidationDeleteErrorStillInvalid(t *testing.T) {
	tests := []struct {
		name string
		key  string
		head []byte
		size int64
	}{
		{"oversized", videoTestPendingKey("mp4"), videoTestMP4Head(), int64(MaxVideoBytes) + 1},
		{"bad signature", videoTestPendingKey("mp4"), []byte("hello world, not a video"), int64(len("hello world, not a video"))},
		{"ext mismatch", videoTestPendingKey("webm"), videoTestMP4Head(), int64(32)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{
				inspectSize: tt.size,
				inspectHead: tt.head,
				deleteErr:   errors.New("delete failed"),
			}
			repo := testsupport.NewStubRepo()
			svc := newVideoTestService(repo, storage)

			input := validInput()
			input.VideoKey = tt.key

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput),
				"a failed cleanup must keep the validation error, got %v", err)
			assert.Equal(t, []string{tt.key}, storage.deleteKeys,
				"the invalid pending object must still be offered for deletion")
			assert.Empty(t, storage.copySrc)
			assert.Empty(t, repo.Items)
		})
	}
}

func TestVideo_Update_VideoKeyValidationDeleteErrorStillInvalid(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	storage := &fakeMediaStorage{
		inspectSize: int64(MaxVideoBytes) + 1,
		inspectHead: videoTestMP4Head(),
		deleteErr:   errors.New("delete failed"),
	}
	repo := testsupport.NewStubRepo()
	svc := newVideoTestService(repo, storage)
	ctx := context.Background()

	slug := "video-article"
	oldKey := "videos/" + slug + "-abcdef12.mp4"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedVideoArticle(repo, slug, &models.Video{Kind: models.VideoKindFile, URL: oldURL})

	input := validInput()
	input.VideoKey = pending

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput),
		"a failed cleanup must keep the validation error, got %v", err)
	assert.Equal(t, []string{pending}, storage.deleteKeys,
		"the invalid pending object must still be offered for deletion")
	assert.Empty(t, storage.copySrc)
	stored := repo.Items[seededID(repo, slug)]
	require.NotNil(t, stored.Media.Video)
	assert.Equal(t, oldURL, stored.Media.Video.URL, "the stored video must stay untouched")
}

// --- Images: presign, pending uploads, links, order, limits, cleanup ---
// Image presigns, pending keys and links, order and limits, update and delete cleanup.

func TestImages_MaxImagesIsTen(t *testing.T) {
	assert.Equal(t, 10, MaxImages, "at most 10 extra images per article")
}

func TestImage_Presign_AcceptsImages(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		ext         string
	}{
		{"jpeg", "image/jpeg", "jpg"},
		{"png", "image/png", "png"},
		{"webp", "image/webp", "webp"},
		{"gif", "image/gif", "gif"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{presignURL: "https://r2.example/upload?sig=1"}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, storage, &fakeImageStorage{}, nil)

			before := time.Now()
			upload, err := svc.media.PresignImageUpload(context.Background(), UploadRequest{
				ContentType: tt.contentType,
				Size:        1024,
			})

			require.NoError(t, err)
			require.NotNil(t, upload)
			assert.Equal(t, "https://r2.example/upload?sig=1", upload.UploadURL,
				"the upload URL must be what storage returned")
			assert.Regexp(t, regexp.MustCompile(`^pending/images/[0-9a-f]{32}\.`+tt.ext+`$`), upload.Key,
				"the key must be pending/images/<32 hex>.<ext from type>")
			require.Len(t, storage.presignKeys, 1)
			assert.Equal(t, upload.Key, storage.presignKeys[0])
			assert.Equal(t, []string{tt.contentType}, storage.presignType)
			assert.Equal(t, []int64{1024}, storage.presignSize)
			require.Len(t, storage.presignTTL, 1)
			assert.Equal(t, VideoUploadTTL, storage.presignTTL[0],
				"storage must receive the 15 minute TTL")
			assert.WithinDuration(t, before.Add(VideoUploadTTL), upload.ExpiresAt, 2*time.Minute,
				"ExpiresAt must be now plus 15 minutes")
			assert.Empty(t, repo.Items)
		})
	}
}

func TestImage_Presign_RejectsTypeAndSize(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		size        int64
	}{
		{"mp4 video", "video/mp4", 1024},
		{"webm video", "video/webm", 1024},
		{"tiff image", "image/tiff", 1024},
		{"bmp image", "image/bmp", 1024},
		{"jpg mime alias", "image/jpg", 1024},
		{"empty type", "", 1024},
		{"upper MIME", "IMAGE/JPEG", 1024},
		{"json", "application/json", 1024},
		{"zero size", "image/jpeg", 0},
		{"negative size", "image/png", -1},
		{"over limit", "image/jpeg", int64(MaxCoverBytes) + 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &fakeMediaStorage{presignURL: "https://r2.example/upload"}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, storage, &fakeImageStorage{}, nil)

			upload, err := svc.media.PresignImageUpload(context.Background(), UploadRequest{
				ContentType: tt.contentType,
				Size:        tt.size,
			})

			require.Error(t, err)
			assert.Nil(t, upload)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, storage.presignKeys, "invalid input must not reach storage")
			assert.Empty(t, repo.Items)
		})
	}
}

func TestImage_Presign_AtMaxSizeOk(t *testing.T) {
	storage := &fakeMediaStorage{presignURL: "https://r2.example/upload"}
	svc := newImageTestService(testsupport.NewStubRepo(), storage, &fakeImageStorage{}, nil)

	upload, err := svc.media.PresignImageUpload(context.Background(), UploadRequest{
		ContentType: "image/jpeg",
		Size:        int64(MaxCoverBytes),
	})

	require.NoError(t, err)
	require.NotNil(t, upload)
	assert.Regexp(t, regexp.MustCompile(`^pending/images/[0-9a-f]{32}\.jpg$`), upload.Key)
}

func TestImage_Presign_StorageErrorUnavailable(t *testing.T) {
	storage := &fakeMediaStorage{presignErr: errors.New("r2 is down")}
	svc := newImageTestService(testsupport.NewStubRepo(), storage, &fakeImageStorage{}, nil)

	upload, err := svc.media.PresignImageUpload(context.Background(), UploadRequest{
		ContentType: "image/jpeg",
		Size:        1024,
	})

	require.Error(t, err)
	assert.Nil(t, upload)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a storage outage must surface ErrServiceUnavailable, got %v", err)
}

func TestImage_Presign_NoStorageUnavailable(t *testing.T) {
	svc := newsServiceOver(testsupport.NewStubRepo(), slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)

	upload, err := svc.media.PresignImageUpload(context.Background(), UploadRequest{
		ContentType: "image/jpeg",
		Size:        1024,
	})

	require.Error(t, err)
	assert.Nil(t, upload)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a missing media storage must surface ErrServiceUnavailable, got %v", err)
}

func TestImage_Create_PendingSuccess(t *testing.T) {
	tests := []struct {
		name string
		ext  string
		head []byte
		size int64
	}{
		{"jpg", "jpg", fetchTestJPEG, 12345},
		{"png at max size", "png", fetchTestPNG, int64(MaxCoverBytes)},
		{"webp", "webp", coverTestWEBP, 100},
		{"gif", "gif", imageTestGIF, 100},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pending := imageTestPendingKey(tt.ext)
			storage := &fakeMediaStorage{
				inspectSize: tt.size,
				inspectHead: tt.head,
				copyURL:     coverTestPublicBaseURL + "/images/final-abcdef12." + tt.ext,
			}
			repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
			svc := newImageTestService(repo, storage, &fakeImageStorage{}, nil)

			input := validInput()
			input.Images = imageInputs(pending)

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			require.NotNil(t, created)
			require.Len(t, testsupport.PhotoURLs(created.Media.Images), 1, "a valid pending object must attach one image")
			assert.Equal(t, storage.copyURL, testsupport.PhotoURLs(created.Media.Images)[0])
			assert.Equal(t, storage.copyURL, testsupport.PhotoURLs(repo.Items[created.ID].Media.Images)[0],
				"the copied image URL must be persisted")
			require.Len(t, storage.inspectKeys, 1)
			assert.Equal(t, pending, storage.inspectKeys[0])
			require.Len(t, storage.inspectN, 1)
			assert.Equal(t, 512, storage.inspectN[0], "Inspect must read the first 512 bytes")
			require.Len(t, storage.copySrc, 1)
			assert.Equal(t, pending, storage.copySrc[0])
			require.Len(t, storage.copyDst, 1)
			assertImageDstKey(t, storage.copyDst[0], created.Slug, tt.ext,
				"the copy destination must be images/<slug>-<8 hex>.<ext>")
			assert.Contains(t, storage.deleteKeys, pending,
				"the pending object must be deleted afterwards")
			assert.Equal(t, 1, repo.updateCalls, "images are stored after the row INSERT, then one Update")
		})
	}
}

func TestImage_Create_MixedOrderPreserved(t *testing.T) {
	pending := imageTestPendingKey("png")
	media := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: fetchTestPNG,
		copyURL:     coverTestPublicBaseURL + "/images/mixed-aaaaaaaa.png",
		uploadURL:   coverTestPublicBaseURL + "/images/mixed-bbbbbbbb.jpg",
	}
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)

	link := "https://pics.example/shot"
	input := validInput()
	input.Images = imageInputs(pending, link)

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Equal(t, []string{media.copyURL, media.uploadURL}, testsupport.PhotoURLs(created.Media.Images),
		"the saved ImageURLs must follow the request order exactly")
	assert.Equal(t, testsupport.PhotoURLs(created.Media.Images), testsupport.PhotoURLs(repo.Items[created.ID].Media.Images),
		"the ordered ImageURLs must be persisted")
	require.Len(t, fetcher.calls, 1, "the external link must be fetched exactly once")
	assert.Equal(t, link, fetcher.calls[0])
	require.Len(t, media.uploadKeys, 1)
	assertImageDstKey(t, media.uploadKeys[0], created.Slug, "jpg",
		"the fetched JPEG must be stored under the slug key with the MIME ext")
	assert.Equal(t, []string{"image/jpeg"}, media.uploadTypes)
	assert.Equal(t, fetchTestJPEG, media.uploadBody, "the fetched bytes must be uploaded")
	require.Len(t, media.copyDst, 1)
	assertImageDstKey(t, media.copyDst[0], created.Slug, "png")
	assert.Contains(t, media.deleteKeys, pending)
}

func TestImage_Create_ExternalSuccessExtFromMIME(t *testing.T) {
	media := &fakeMediaStorage{uploadURL: coverTestPublicBaseURL + "/images/ext-cccccccc.webp"}
	fetcher := &fakeFetcher{data: coverTestWEBP, mime: "image/webp"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)

	input := validInput()
	input.Images = imageInputs("https://pics.example/image.png")

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, testsupport.PhotoURLs(created.Media.Images), 1)
	assert.Equal(t, media.uploadURL, testsupport.PhotoURLs(created.Media.Images)[0],
		"the external URL must be replaced by the stored object URL")
	require.Len(t, media.uploadKeys, 1)
	assertImageDstKey(t, media.uploadKeys[0], created.Slug, "webp",
		"the key ext must come from the fetched MIME, not the link suffix")
	assert.Equal(t, []string{"image/webp"}, media.uploadTypes)
}

func TestImage_Create_RejectedBeforeStorage(t *testing.T) {
	hex32 := "0123456789abcdef0123456789abcdef"
	link := "https://pics.example/a"
	otherLink := "https://pics.example/b"
	tests := []struct {
		name   string
		images []string
	}{
		{"eleven items", imageTestElevenKeys()},
		{"duplicate pending", []string{imageTestPendingKey("jpg"), imageTestPendingKey("jpg")}},
		{"duplicate links", []string{link, link}},
		{"duplicate foreign is still duplicate", []string{link, otherLink, link}},
		{"videos key", []string{coverTestPublicBaseURL + "/videos/x-12345678.mp4"}},
		{"ad format key", []string{coverTestPublicBaseURL + "/ad-formats/x-12345678.png"}},
		{"traversal in storage url", []string{coverTestPublicBaseURL + "/images/../videos/x.mp4"}},
		{"empty string", []string{""}},
		{"blank string", []string{"   "}},
		{"non-url text", []string{"just some text, not a url"}},
		{"ftp scheme", []string{"ftp://example.com/x.jpg"}},
		{"videos prefix", []string{"pending/videos/" + hex32 + ".mp4"}},
		{"images prefix with mp4", []string{"pending/images/" + hex32 + ".mp4"}},
		{"short hex", []string{"pending/images/abc123.jpg"}},
		{"31 hex", []string{"pending/images/" + hex32[:31] + ".jpg"}},
		{"33 hex", []string{"pending/images/" + hex32 + "a.jpg"}},
		{"traversal", []string{"pending/images/../evil.jpg"}},
		{"unknown ext", []string{"pending/images/" + hex32 + ".bmp"}},
		{"jpeg ext is not canonical", []string{"pending/images/" + hex32 + ".jpeg"}},
		{"upper ext", []string{"pending/images/" + hex32 + ".JPG"}},
		{"upper hex", []string{"pending/images/" + "0123456789ABCDEF0123456789ABCDEF" + ".jpg"}},
		{"bare name", []string{"evil.jpg"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{
				inspectSize: 8,
				inspectHead: fetchTestJPEG,
				copyURL:     coverTestPublicBaseURL + "/images/x-abcdef12.jpg",
				uploadURL:   coverTestPublicBaseURL + "/images/x-abcdef12.jpg",
			}
			fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, media, nil, fetcher)

			input := validInput()
			input.Images = imageInputs(tt.images...)

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Zero(t, repo.CreateCalls, "a rejected image list must be refused before any repository write")
			assert.Empty(t, repo.Items)
			assert.Empty(t, media.inspectKeys, "a rejected image list must not reach storage")
			assert.Empty(t, media.copySrc)
			assert.Empty(t, media.deleteKeys, "a rejected image list must delete nothing")
			assert.Empty(t, media.uploadKeys, "a rejected image list must not upload")
			assert.Empty(t, fetcher.calls, "a rejected image list must not fetch")
		})
	}
}

func TestImage_Create_PendingNotFound(t *testing.T) {
	media := &fakeMediaStorage{inspectErr: errs.ErrObjectNotFound}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)

	input := validInput()
	input.Images = imageInputs(imageTestPendingKey("jpg"))

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "a missing pending object must be invalid, got %v", err)
	assert.Equal(t, []string{imageTestPendingKey("jpg")}, media.inspectKeys)
	assert.Empty(t, media.deleteKeys, "a missing object must not be deleted")
	assert.Empty(t, media.copySrc, "a missing object must not be copied")
	assert.Empty(t, repo.Items, "no row may survive a missing pending object")
}

func TestImage_Create_PendingOversized(t *testing.T) {
	pending := imageTestPendingKey("jpg")
	media := &fakeMediaStorage{
		inspectSize: int64(MaxCoverBytes) + 1,
		inspectHead: fetchTestJPEG,
	}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)

	input := validInput()
	input.Images = imageInputs(pending)

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Equal(t, []string{pending}, media.deleteKeys,
		"an oversized pending object must be deleted right away")
	assert.Empty(t, media.copySrc)
	assert.Empty(t, repo.Items)
}

func TestImage_Create_PendingBadSignature(t *testing.T) {
	tests := []struct {
		name string
		key  string
		head []byte
	}{
		{"plain text as jpg", imageTestPendingKey("jpg"), []byte("hello world, not an image")},
		{"png as jpg", imageTestPendingKey("jpg"), fetchTestPNG},
		{"jpeg as png", imageTestPendingKey("png"), fetchTestJPEG},
		{"webp as gif", imageTestPendingKey("gif"), coverTestWEBP},
		{"gif as webp", imageTestPendingKey("webp"), imageTestGIF},
		{"short input", imageTestPendingKey("jpg"), []byte{0x00, 0x01}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{inspectSize: int64(len(tt.head)), inspectHead: tt.head}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)

			input := validInput()
			input.Images = imageInputs(tt.key)

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Equal(t, []string{tt.key}, media.deleteKeys,
				"an invalid pending object must be deleted right away")
			assert.Empty(t, media.copySrc, "bad content must not be copied")
			assert.Empty(t, repo.Items)
		})
	}
}

func TestImage_Create_PendingInspectErrorUnavailable(t *testing.T) {
	media := &fakeMediaStorage{inspectErr: errors.New("r2 is down")}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)

	input := validInput()
	input.Images = imageInputs(imageTestPendingKey("jpg"))

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a storage outage must surface ErrServiceUnavailable, got %v", err)
	assert.Empty(t, media.deleteKeys, "a storage outage must delete nothing")
	assert.Empty(t, repo.Items)
}

func TestImage_Create_PendingValidationDeleteErrorStillInvalid(t *testing.T) {
	tests := []struct {
		name string
		key  string
		head []byte
		size int64
	}{
		{"oversized", imageTestPendingKey("jpg"), fetchTestJPEG, int64(MaxCoverBytes) + 1},
		{"bad signature", imageTestPendingKey("png"), fetchTestJPEG, int64(len(fetchTestJPEG))},
		{"ext mismatch", imageTestPendingKey("gif"), coverTestWEBP, int64(len(coverTestWEBP))},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{
				inspectSize: tt.size,
				inspectHead: tt.head,
				deleteErr:   errors.New("delete failed"),
			}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)

			input := validInput()
			input.Images = imageInputs(tt.key)

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput),
				"a failed cleanup must keep the validation error, got %v", err)
			assert.Equal(t, []string{tt.key}, media.deleteKeys,
				"the invalid pending object must still be offered for deletion")
			assert.Empty(t, media.copySrc)
			assert.Empty(t, repo.Items)
		})
	}
}

func TestImage_Create_ExternalUnsupportedType(t *testing.T) {
	media := &fakeMediaStorage{}
	fetcher := &fakeFetcher{data: fetchTestTIFF, mime: "image/tiff"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)

	input := validInput()
	input.Images = imageInputs("https://pics.example/image")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Zero(t, repo.CreateCalls,
		"an unsupported fetched image type must be rejected before any repository write")
	assert.Empty(t, media.uploadKeys)
	assert.Empty(t, media.copySrc)
}

func TestImage_Create_ExternalTooLarge(t *testing.T) {
	oversized := make([]byte, MaxCoverBytes+1)
	copy(oversized, fetchTestJPEG)
	media := &fakeMediaStorage{}
	fetcher := &fakeFetcher{data: oversized, mime: "image/jpeg"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)

	input := validInput()
	input.Images = imageInputs("https://pics.example/huge")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrPayloadTooLarge), "expected ErrPayloadTooLarge, got %v", err)
	assert.Zero(t, repo.CreateCalls, "an oversized fetch must be rejected before any repository write")
	assert.Empty(t, media.uploadKeys, "an oversized fetch must not be uploaded")
}

func TestImage_Create_FetchErrors(t *testing.T) {
	invalidErr := errs.NewValidationError("images", "host is blocked")
	plainErr := errors.New("connection reset")
	tests := []struct {
		name     string
		fetchErr error
		check    func(t *testing.T, err error)
	}{
		{"validation stays invalid", invalidErr, func(t *testing.T, err error) {
			t.Helper()
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
		}},
		{"plain error as is", plainErr, func(t *testing.T, err error) {
			t.Helper()
			assert.True(t, errors.Is(err, plainErr), "a fetch error must be returned as-is, got %v", err)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{}
			fetcher := &fakeFetcher{err: tt.fetchErr}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, media, nil, fetcher)

			input := validInput()
			input.Images = imageInputs("https://pics.example/image")

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			tt.check(t, err)
			assert.Zero(t, repo.CreateCalls, "a failed fetch must abort before any repository write")
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, media.copySrc)
		})
	}
}

func TestImage_Create_NilMediaWithPendingUnavailable(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)

	input := validInput()
	input.Images = imageInputs(imageTestPendingKey("jpg"))

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a image pending key with no media storage must surface ErrServiceUnavailable, got %v", err)
	assert.Zero(t, repo.CreateCalls, "no row may be written without media storage")
	assert.Empty(t, repo.Items)
}

func TestImage_Create_NilMediaWithLinkUnavailable(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}, nil, nil, nil)

	input := validInput()
	input.Images = imageInputs("https://pics.example/image")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a image link with no media storage must surface ErrServiceUnavailable, got %v", err)
	assert.Zero(t, repo.CreateCalls, "no row may be written without media storage")
}

func TestImage_Create_NilFetcherWithLinkUnavailable(t *testing.T) {
	media := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, nil)

	input := validInput()
	input.Images = imageInputs("https://pics.example/image")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a image link with no fetcher must surface ErrServiceUnavailable, got %v", err)
	assert.Zero(t, repo.CreateCalls, "no row may be written without a fetcher")
	assert.Empty(t, media.uploadKeys)
}

func TestImage_Create_CopyErrorRemovesRow(t *testing.T) {
	media := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: fetchTestJPEG,
		copyErr:     errors.New("copy failed"),
	}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)

	input := validInput()
	input.Images = imageInputs(imageTestPendingKey("jpg"))

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a copy failure must surface ErrServiceUnavailable, got %v", err)
	require.Len(t, repo.createIDs, 1, "the row must have been inserted before the copy")
	assert.Equal(t, 1, repo.deleteCalls, "the half-created row must be removed")
	assert.Empty(t, repo.Items)
}

func TestImage_Create_UploadErrorRemovesRow(t *testing.T) {
	media := &fakeMediaStorage{uploadErr: errors.New("storage is down")}
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newImageTestService(repo, media, nil, fetcher)

	input := validInput()
	input.Images = imageInputs("https://pics.example/image")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a failed image upload must surface ErrServiceUnavailable, got %v", err)
	require.Len(t, repo.createIDs, 1, "the row must have been inserted before the upload")
	assert.Equal(t, 1, repo.deleteCalls, "the inserted row must be removed")
	assert.Empty(t, repo.Items, "no orphan row may survive a failed image upload")
	require.Len(t, media.uploadKeys, 1, "the image upload must be attempted once")
}

func TestImage_Create_SaveFailureCleansNewObjects(t *testing.T) {
	pending := imageTestPendingKey("jpg")
	media := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: fetchTestJPEG,
		echoBase:    coverTestPublicBaseURL,
	}
	fetcher := &fakeFetcher{data: fetchTestPNG, mime: "image/png"}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	repo.UpdateErr = errors.New("database is down")
	svc := newImageTestService(repo, media, nil, fetcher)

	input := validInput()
	input.Images = imageInputs(pending, "https://pics.example/image")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err, "a failed image URL save must fail the create")
	assert.Nil(t, created)
	require.Len(t, media.copyDst, 1, "the pending object must have been copied before the save")
	require.Len(t, media.uploadKeys, 1, "the link must have been uploaded before the save")
	assert.Contains(t, media.deleteKeys, media.copyDst[0],
		"the new copy must be deleted when saving its URL fails")
	assert.Contains(t, media.deleteKeys, media.uploadKeys[0],
		"the new upload must be deleted through media storage when saving its URL fails")
	assert.NotContains(t, media.deleteKeys, pending,
		"the pending object must stay so the editor can retry")
	assert.Equal(t, 1, repo.deleteCalls, "the inserted row must be removed")
	assert.Empty(t, repo.Items)
}

func TestImage_Create_SaveFailureAfterLinkUploadDeletesUploadedKey(t *testing.T) {
	media := &fakeMediaStorage{echoBase: coverTestPublicBaseURL}
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	repo.UpdateErr = errors.New("database is down")
	svc := newImageTestService(repo, media, nil, fetcher)

	input := validInput()
	input.Images = imageInputs("https://pics.example/image")

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err, "a failed image URL save must fail the create")
	assert.Nil(t, created)
	require.Len(t, media.uploadKeys, 1, "the link must have been uploaded before the save")
	assert.Contains(t, media.deleteKeys, media.uploadKeys[0],
		"the uploaded link object must be deleted through media storage after a save failure")
	assert.Equal(t, 1, repo.deleteCalls, "the inserted row must be removed")
	assert.Empty(t, repo.Items, "no orphan row may survive a failed image URL save")
}

func TestImage_Update_KeepCurrent(t *testing.T) {
	media := &fakeMediaStorage{}
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)
	ctx := context.Background()

	slug := "image-article"
	old1 := coverTestPublicBaseURL + "/images/" + slug + "-aaaaaaaa.jpg"
	old2 := coverTestPublicBaseURL + "/images/" + slug + "-bbbbbbbb.png"
	seedImageArticle(repo, slug, []string{old1, old2})

	input := validInput()
	input.Images = imageInputs(old2, old1)

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, []string{old2, old1}, testsupport.PhotoURLs(updated.Media.Images), "kept images must stay in the requested order")
	assert.Equal(t, []string{old2, old1}, testsupport.PhotoURLs(repo.Items[seededID(repo, slug)].Media.Images))
	assert.Empty(t, media.inspectKeys, "keeping images must not touch storage")
	assert.Empty(t, media.copySrc)
	assert.Empty(t, media.deleteKeys, "keeping images must delete nothing")
	assert.Empty(t, media.uploadKeys)
	assert.Empty(t, fetcher.calls)
}

func TestImage_Update_NilImagesKeepsExisting(t *testing.T) {
	media := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	old := []string{coverTestPublicBaseURL + "/images/" + slug + "-aaaaaaaa.jpg"}
	seedImageArticle(repo, slug, old)

	updated, err := svc.Update(ctx, slug, validInput())

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, old, testsupport.PhotoURLs(updated.Media.Images), "an update without images must keep the existing list")
	assert.Empty(t, media.inspectKeys)
	assert.Empty(t, media.deleteKeys)
}

func TestImage_Update_KeepNeedsNothing(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)
	ctx := context.Background()

	slug := "image-article"
	old := []string{
		coverTestPublicBaseURL + "/images/" + slug + "-aaaaaaaa.jpg",
		coverTestPublicBaseURL + "/images/" + slug + "-bbbbbbbb.png",
	}
	seedImageArticle(repo, slug, old)

	input := validInput()
	input.Images = imageInputs(old[0], old[1])

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, old, testsupport.PhotoURLs(updated.Media.Images), "kept images need no storage at all")
}

func TestImage_Update_FullReplaceOrderAndCleanup(t *testing.T) {
	pending := imageTestPendingKey("jpg")
	media := &fakeMediaStorage{
		inspectSize: 200,
		inspectHead: fetchTestJPEG,
		echoBase:    coverTestPublicBaseURL,
	}
	fetcher := &fakeFetcher{data: fetchTestPNG, mime: "image/png"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)
	ctx := context.Background()

	slug := "image-article"
	oldKey := "images/" + slug + "-aaaaaaaa.jpg"
	droppedKey := "images/" + slug + "-bbbbbbbb.png"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	droppedURL := coverTestPublicBaseURL + "/" + droppedKey
	seedImageArticle(repo, slug, []string{droppedURL, oldURL})

	link := "https://pics.example/shot"
	input := validInput()
	input.Images = imageInputs(pending, oldURL, link)

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	require.Len(t, media.copyDst, 1)
	require.Len(t, media.uploadKeys, 1)
	copyURL, uploadURL := coverTestPublicBaseURL+"/"+media.copyDst[0], coverTestPublicBaseURL+"/"+media.uploadKeys[0]
	require.Equal(t, []string{copyURL, oldURL, uploadURL}, testsupport.PhotoURLs(updated.Media.Images),
		"the saved ImageURLs must follow the request order exactly: pending, kept, external")
	assert.Equal(t, testsupport.PhotoURLs(updated.Media.Images), testsupport.PhotoURLs(repo.Items[seededID(repo, slug)].Media.Images))
	assertImageDstKey(t, media.copyDst[0], slug, "jpg")
	assertImageDstKey(t, media.uploadKeys[0], slug, "png")
	assert.Contains(t, media.deleteKeys, pending, "the pending object must be deleted after the save")
	assert.Contains(t, media.deleteKeys, droppedKey, "the dropped image must be deleted after the save")
	assert.NotContains(t, media.deleteKeys, oldKey, "the kept image must survive")
}

func TestImage_Update_ClearWithEmpty(t *testing.T) {
	media := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	key1 := "images/" + slug + "-aaaaaaaa.jpg"
	key2 := "images/" + slug + "-bbbbbbbb.png"
	seedImageArticle(repo, slug, []string{
		coverTestPublicBaseURL + "/" + key1,
		coverTestPublicBaseURL + "/" + key2,
	})

	input := validInput()
	input.Images = imageInputs()

	updated, err := svc.Update(ctx, slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Empty(t, testsupport.PhotoURLs(updated.Media.Images), "empty Images must clear the list")
	assert.Empty(t, testsupport.PhotoURLs(repo.Items[seededID(repo, slug)].Media.Images))
	assert.ElementsMatch(t, []string{key1, key2}, media.deleteKeys,
		"clearing must delete all previously owned images")
}

func TestImage_Update_RejectsNonPhotoStorageURL(t *testing.T) {
	slug := "image-article"
	currentURL := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
	tests := []struct {
		name string
		raw  string
	}{
		{"videos key", coverTestPublicBaseURL + "/videos/x-12345678.mp4"},
		{"ad format key", coverTestPublicBaseURL + "/ad-formats/x-12345678.png"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{}
			fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, media, nil, fetcher)
			ctx := context.Background()

			seedImageArticle(repo, slug, []string{currentURL})

			input := validInput()
			input.Images = imageInputs(tt.raw)

			updated, err := svc.Update(ctx, slug, input)

			require.Error(t, err)
			assert.Nil(t, updated)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, media.inspectKeys)
			assert.Empty(t, media.deleteKeys, "a rejected URL must delete nothing")
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, fetcher.calls)
			assert.Equal(t, []string{currentURL}, testsupport.PhotoURLs(repo.Items[seededID(repo, slug)].Media.Images),
				"the stored images must stay untouched")
		})
	}
}

func TestImage_Update_RejectedBeforeStorage(t *testing.T) {
	hex32 := "0123456789abcdef0123456789abcdef"
	link := "https://pics.example/a"
	tests := []struct {
		name   string
		images func(current []string) []string
	}{
		{"eleven items", func([]string) []string { return imageTestElevenKeys() }},
		{"duplicate pending", func([]string) []string {
			return []string{imageTestPendingKey("jpg"), imageTestPendingKey("jpg")}
		}},
		{"duplicate kept", func(current []string) []string {
			return []string{current[0], current[0]}
		}},
		{"duplicate links", func([]string) []string { return []string{link, link} }},
		{"bad pending shape", func([]string) []string {
			return []string{"pending/images/" + hex32 + ".mp4"}
		}},
		{"empty string", func([]string) []string { return []string{""} }},
		{"non-url text", func([]string) []string { return []string{"not a image"} }},
		{"video storage url", func([]string) []string {
			return []string{coverTestPublicBaseURL + "/videos/other-12345678.mp4"}
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{inspectSize: 8, inspectHead: fetchTestJPEG}
			fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, media, nil, fetcher)
			ctx := context.Background()

			slug := "image-article"
			current := []string{coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"}
			seedImageArticle(repo, slug, current)

			input := validInput()
			input.Images = imageInputs(tt.images(current)...)

			updated, err := svc.Update(ctx, slug, input)

			require.Error(t, err)
			assert.Nil(t, updated)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Empty(t, media.inspectKeys, "a rejected image list must not reach storage")
			assert.Empty(t, media.copySrc)
			assert.Empty(t, media.deleteKeys, "a rejected image list must delete nothing")
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, fetcher.calls)
			assert.Equal(t, current, testsupport.PhotoURLs(repo.Items[seededID(repo, slug)].Media.Images),
				"the stored images must stay untouched")
		})
	}
}

func TestImage_Update_PendingNotFoundDeletesNothing(t *testing.T) {
	media := &fakeMediaStorage{inspectErr: errs.ErrObjectNotFound}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	oldURL := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
	seedImageArticle(repo, slug, []string{oldURL})
	pending := imageTestPendingKey("jpg")

	input := validInput()
	input.Images = imageInputs(pending)

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "a missing pending object must be invalid, got %v", err)
	assert.Equal(t, []string{pending}, media.inspectKeys)
	assert.Empty(t, media.deleteKeys, "a missing object must not be deleted")
	assert.Empty(t, media.copySrc, "a missing object must not be copied")
	assert.Equal(t, []string{oldURL}, testsupport.PhotoURLs(repo.Items[seededID(repo, slug)].Media.Images),
		"the stored images must stay untouched")
}

func TestImage_Update_PendingOversizedDeletesPending(t *testing.T) {
	pending := imageTestPendingKey("jpg")
	media := &fakeMediaStorage{
		inspectSize: int64(MaxCoverBytes) + 1,
		inspectHead: fetchTestJPEG,
	}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	oldURL := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
	seedImageArticle(repo, slug, []string{oldURL})

	input := validInput()
	input.Images = imageInputs(pending)

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
	assert.Equal(t, []string{pending}, media.deleteKeys,
		"an oversized pending object must be deleted right away")
	assert.Empty(t, media.copySrc)
	assert.Equal(t, []string{oldURL}, testsupport.PhotoURLs(repo.Items[seededID(repo, slug)].Media.Images),
		"the stored images must stay untouched")
}

func TestImage_Update_PendingBadSignatureDeletesPending(t *testing.T) {
	tests := []struct {
		name string
		key  string
		head []byte
	}{
		{"plain text as jpg", imageTestPendingKey("jpg"), []byte("hello world, not an image")},
		{"png as jpg", imageTestPendingKey("jpg"), fetchTestPNG},
		{"jpeg as png", imageTestPendingKey("png"), fetchTestJPEG},
		{"short input", imageTestPendingKey("jpg"), []byte{0x00, 0x01}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{inspectSize: int64(len(tt.head)), inspectHead: tt.head}
			repo := testsupport.NewStubRepo()
			svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
			ctx := context.Background()

			slug := "image-article"
			oldURL := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
			seedImageArticle(repo, slug, []string{oldURL})

			input := validInput()
			input.Images = imageInputs(tt.key)

			updated, err := svc.Update(ctx, slug, input)

			require.Error(t, err)
			assert.Nil(t, updated)
			assert.True(t, errors.Is(err, errs.ErrInvalidInput), "expected ErrInvalidInput, got %v", err)
			assert.Equal(t, []string{tt.key}, media.deleteKeys,
				"an invalid pending object must be deleted right away")
			assert.Empty(t, media.copySrc, "bad content must not be copied")
			assert.Equal(t, []string{oldURL}, testsupport.PhotoURLs(repo.Items[seededID(repo, slug)].Media.Images),
				"the stored images must stay untouched")
		})
	}
}

func TestImage_Update_PendingInspectErrorDeletesNothing(t *testing.T) {
	media := &fakeMediaStorage{inspectErr: errors.New("r2 is down")}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	oldURL := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
	seedImageArticle(repo, slug, []string{oldURL})
	pending := imageTestPendingKey("jpg")

	input := validInput()
	input.Images = imageInputs(pending)

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a storage outage must surface ErrServiceUnavailable, got %v", err)
	assert.Empty(t, media.deleteKeys, "a storage outage must delete nothing")
	assert.Equal(t, []string{oldURL}, testsupport.PhotoURLs(repo.Items[seededID(repo, slug)].Media.Images),
		"the stored images must stay untouched")
}

func TestImage_Update_SaveFailureKeepsOld(t *testing.T) {
	pending := imageTestPendingKey("jpg")
	media := &fakeMediaStorage{
		inspectSize: 200,
		inspectHead: fetchTestJPEG,
		echoBase:    coverTestPublicBaseURL,
	}
	fetcher := &fakeFetcher{data: fetchTestPNG, mime: "image/png"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)
	ctx := context.Background()

	slug := "image-article"
	oldKey := "images/" + slug + "-aaaaaaaa.jpg"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedImageArticle(repo, slug, []string{oldURL})
	repo.UpdateErr = errors.New("database is down")

	input := validInput()
	input.Images = imageInputs(pending, "https://pics.example/shot")

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	require.Len(t, media.copyDst, 1, "the new copy must have been written before the save")
	require.Len(t, media.uploadKeys, 1, "the new upload must have been written before the save")
	assert.Contains(t, media.deleteKeys, media.copyDst[0], "the new copy must be deleted")
	assert.Contains(t, media.deleteKeys, media.uploadKeys[0], "the new upload must be deleted")
	assert.NotContains(t, media.deleteKeys, oldKey, "the old image must survive a failed update")
	assert.NotContains(t, media.deleteKeys, pending, "the pending object must stay so the editor can retry")
	assert.Equal(t, []string{oldURL}, testsupport.PhotoURLs(repo.Items[seededID(repo, slug)].Media.Images),
		"the stored images must stay untouched")
}

func TestImage_Update_CopyErrorKeepsOld(t *testing.T) {
	pending := imageTestPendingKey("jpg")
	media := &fakeMediaStorage{
		inspectSize: 200,
		inspectHead: fetchTestJPEG,
		copyErr:     errors.New("copy failed"),
	}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	oldKey := "images/" + slug + "-abcdef12.jpg"
	oldURL := coverTestPublicBaseURL + "/" + oldKey
	seedImageArticle(repo, slug, []string{oldURL})

	input := validInput()
	input.Images = imageInputs(pending)

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"a copy failure must surface ErrServiceUnavailable, got %v", err)
	require.Len(t, media.copySrc, 1, "the pending object must have been copied before the failure")
	assert.Equal(t, pending, media.copySrc[0])
	assert.NotContains(t, media.deleteKeys, oldKey, "the old image must survive a failed copy")
	assert.NotContains(t, media.deleteKeys, pending, "a failed copy must delete nothing")
	assert.Equal(t, []string{oldURL}, testsupport.PhotoURLs(repo.Items[seededID(repo, slug)].Media.Images),
		"the stored images must stay untouched")
}

func TestImage_Update_UploadErrorKeepsOld(t *testing.T) {
	media := &fakeMediaStorage{uploadErr: errors.New("storage is down")}
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	repo := testsupport.NewStubRepo()
	svc := newImageTestService(repo, media, nil, fetcher)
	ctx := context.Background()

	slug := "image-article"
	oldURL := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
	seedImageArticle(repo, slug, []string{oldURL})

	input := validInput()
	input.Images = imageInputs("https://pics.example/image")

	updated, err := svc.Update(ctx, slug, input)

	require.Error(t, err)
	assert.Nil(t, updated)
	assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
		"an upload failure must surface ErrServiceUnavailable, got %v", err)
	require.Len(t, media.uploadKeys, 1, "the image upload must be attempted once")
	assert.Empty(t, media.deleteKeys, "a failed upload stores nothing to clean up")
	assert.Equal(t, []string{oldURL}, testsupport.PhotoURLs(repo.Items[seededID(repo, slug)].Media.Images),
		"the stored images must stay untouched")
}

func TestImage_Delete_RemovesOwnedImages(t *testing.T) {
	media := &fakeMediaStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	key1 := "images/" + slug + "-aaaaaaaa.jpg"
	key2 := "images/" + slug + "-bbbbbbbb.png"
	seeded := seedImageArticle(repo.StubRepo, slug, []string{
		coverTestPublicBaseURL + "/" + key1,
		coverTestPublicBaseURL + "/" + key2,
	})

	err := svc.Delete(ctx, seeded.Slug)

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{key1, key2}, media.deleteKeys,
		"deleting the article must delete every owned image")
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestImage_Delete_StorageErrorStillSucceeds(t *testing.T) {
	media := &fakeMediaStorage{deleteErr: errors.New("r2 is down")}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	key := "images/" + slug + "-abcdef12.jpg"
	seeded := seedImageArticle(repo.StubRepo, slug, []string{coverTestPublicBaseURL + "/" + key})

	err := svc.Delete(ctx, seeded.Slug)

	require.NoError(t, err, "a image cleanup failure must not fail the article deletion")
	assert.Equal(t, []string{key}, media.deleteKeys)
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestImage_Delete_SkipsNotOwned(t *testing.T) {
	media := &fakeMediaStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	slug := "image-article"
	ownedKey := "images/" + slug + "-abcdef12.jpg"
	seeded := seedImageArticle(repo.StubRepo, slug, []string{
		coverTestPublicBaseURL + "/" + ownedKey,
		"https://other.example/pic.jpg",
		coverTestPublicBaseURL + "/covers/shared.jpg",
	})

	err := svc.Delete(ctx, seeded.Slug)

	require.NoError(t, err)
	assert.Equal(t, []string{ownedKey}, media.deleteKeys,
		"only URLs under publicBaseURL + /images/ are owned")
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestImage_Delete_NoImagesNoStorageCall(t *testing.T) {
	media := &fakeMediaStorage{}
	repo := &deleteCountingRepo{StubRepo: testsupport.NewStubRepo()}
	svc := newImageTestService(repo, media, &fakeImageStorage{}, nil)
	ctx := context.Background()

	seeded := seedImageArticle(repo.StubRepo, "image-article", nil)

	err := svc.Delete(ctx, seeded.Slug)

	require.NoError(t, err)
	assert.Empty(t, media.deleteKeys, "deleting an article without images must not touch storage")
	assert.Equal(t, 1, repo.deleteCalls)
	assert.NotContains(t, repo.Items, seeded.ID)
}

func TestImage_Delete_NoMediaWithOwnedImagesSucceeds(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newsServiceOver(repo, slog.New(&captureHandler{}), nil, nil, coverTestPublicBaseURL, nil, nil, nil, nil)
	ctx := context.Background()

	slug := "image-article"
	seeded := seedImageArticle(repo, slug, []string{
		coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg",
	})

	var err error

	require.NotPanics(t, func() {
		err = svc.Delete(ctx, seeded.Slug)
	}, "deleting owned images without media storage must not panic")
	require.NoError(t, err)
	assert.NotContains(t, repo.Items, seeded.ID)
}

// --- Media sniffing ---

// TestSniffVideo_DetectsSupportedVideoTypes pins that ISO BMFF bytes (ftyp at
// offset 4) map onto video/mp4, EBML magic maps onto video/webm, and that
// images, text, empty and truncated inputs are not mistaken for video.
func TestSniffVideo_DetectsSupportedVideoTypes(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want string
	}{
		{
			name: "mp4 isom",
			data: []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x00, 0x00},
			want: "video/mp4",
		},
		{
			name: "mp4 mp42",
			data: []byte{0x00, 0x00, 0x00, 0x20, 'f', 't', 'y', 'p', 'm', 'p', '4', '2', 0x00, 0x00, 0x00, 0x00},
			want: "video/mp4",
		},
		{
			name: "webm",
			data: []byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F, 0x42, 0x86, 0x81, 0x01, 0x42, 0xF7, 0x81, 0x01},
			want: "video/webm",
		},
		{
			name: "png is not video",
			data: []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D},
			want: "",
		},
		{
			name: "jpeg is not video",
			data: []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01},
			want: "",
		},
		{
			name: "plain text is not video",
			data: []byte("just some plain text, not a video at all"),
			want: "",
		},
		{
			name: "empty input",
			data: []byte{},
			want: "",
		},
		{
			name: "nil input",
			data: nil,
			want: "",
		},
		{
			name: "shorter than ftyp window",
			data: []byte{0x00, 0x00, 0x00},
			want: "",
		},
		{
			name: "shorter than ebml magic",
			data: []byte{0x1A, 0x45, 0xDF},
			want: "",
		},
		{
			name: "short text",
			data: []byte("short"),
			want: "",
		},
		{
			name: "seven bytes are not enough",
			data: []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y'},
			want: "",
		},
		{
			name: "ftyp at offset zero is not mp4",
			data: []byte{'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x00, 0x00},
			want: "",
		},
		{
			name: "ftyp at offset five is not mp4",
			data: []byte{0x00, 0x00, 0x00, 0x00, 0x00, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, sniffVideo(tt.data))
		})
	}
}

// --- WebP conversion: every new photo goes through the image processor ---
// The fake processor records exactly which bytes were converted; the storage
// fakes prove that only the converted bytes are stored under a .webp key.

func TestService_Create_ProcessorStoresUploadedCoverAsWebP(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/converted.webp"}
	repo := testsupport.NewStubRepo()
	uploaded := append([]byte(nil), fetchTestJPEG...)
	processor := &fakeImageProcessor{output: coverTestWEBP}
	svc := webPTestService(repo, storage, nil, nil, processor)

	input := validInput()
	input.Cover = &CoverUpload{
		Body:        bytes.NewReader(uploaded),
		Filename:    "source.jpg",
		ContentType: "image/jpeg",
		Size:        int64(len(uploaded)),
	}

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, processor.inputs, 1, "the uploaded cover must be converted exactly once")
	assert.Equal(t, uploaded, processor.inputs[0])
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], created.Slug, "webp",
		"a converted cover must be stored under a .webp key")
	assert.Equal(t, []string{"image/webp"}, storage.uploadTypes)
	assert.Equal(t, coverTestWEBP, storage.uploadBody, "only the converted bytes may be stored")
	assert.Equal(t, storage.uploadURL, created.Media.Cover.URL)
	assert.Equal(t, storage.uploadURL, repo.Items[created.ID].Media.Cover.URL,
		"the converted cover URL must be persisted on the article")
}

func TestService_Create_ProcessorConvertsPastedCover(t *testing.T) {
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/fetched.webp"}
	repo := testsupport.NewStubRepo()
	fetched := append([]byte(nil), fetchTestPNG...)
	fetcher := &fakeFetcher{data: fetched, mime: "image/png"}
	processor := &fakeImageProcessor{output: coverTestWEBP}
	svc := webPTestService(repo, storage, nil, fetcher, processor)

	input := validInput()
	input.CoverURL = "https://pics.example/pasted-cover"

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, fetcher.calls, 1, "the pasted cover must be fetched")
	require.Len(t, processor.inputs, 1, "the fetched cover bytes must be converted")
	assert.Equal(t, fetched, processor.inputs[0])
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], created.Slug, "webp")
	assert.Equal(t, []string{"image/webp"}, storage.uploadTypes)
	assert.Equal(t, coverTestWEBP, storage.uploadBody)
	assert.Equal(t, storage.uploadURL, created.Media.Cover.URL)
}

func TestImage_Create_ProcessorConvertsPendingUploadWithoutCopy(t *testing.T) {
	pending := imageTestPendingKey("jpg")
	media := &fakeMediaStorage{
		inspectSize:  int64(len(fetchTestJPEG)),
		inspectHead:  fetchTestJPEG,
		downloadData: fetchTestJPEG,
		uploadURL:    coverTestPublicBaseURL + "/images/converted.webp",
	}
	repo := testsupport.NewStubRepo()
	processor := &fakeImageProcessor{output: coverTestWEBP}
	svc := webPTestService(repo, nil, media, nil, processor)

	input := validInput()
	input.Images = imageInputs(pending)

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	assert.Equal(t, []string{pending}, media.inspectKeys, "the pending upload must still be inspected")
	require.Len(t, media.downloadKeys, 1, "the pending object must be downloaded for conversion")
	assert.Equal(t, pending, media.downloadKeys[0])
	require.Len(t, media.downloadMax, 1)
	assert.Equal(t, int64(MaxCoverBytes), media.downloadMax[0],
		"the download must be capped with the cover byte limit")
	require.Len(t, processor.inputs, 1)
	assert.Equal(t, fetchTestJPEG, processor.inputs[0])
	require.Len(t, media.uploadKeys, 1)
	assertImageDstKey(t, media.uploadKeys[0], created.Slug, "webp")
	assert.Equal(t, []string{"image/webp"}, media.uploadTypes)
	assert.Equal(t, coverTestWEBP, media.uploadBody)
	assert.Empty(t, media.copySrc, "gallery images must be uploaded, never copied")
	assert.Empty(t, media.copyDst)
	assert.Equal(t, []string{media.uploadURL}, testsupport.PhotoURLs(created.Media.Images))
	assert.Equal(t, []string{pending}, media.deleteKeys,
		"the pending object must be deleted after a successful save")
}

func TestImage_Create_ProcessorConvertsFetchedImageLink(t *testing.T) {
	media := &fakeMediaStorage{uploadURL: coverTestPublicBaseURL + "/images/linked.webp"}
	fetched := append([]byte(nil), fetchTestPNG...)
	fetcher := &fakeFetcher{data: fetched, mime: "image/png"}
	repo := testsupport.NewStubRepo()
	processor := &fakeImageProcessor{output: coverTestWEBP}
	svc := webPTestService(repo, nil, media, fetcher, processor)

	input := validInput()
	input.Images = imageInputs("https://pics.example/shot")

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, fetcher.calls, 1)
	require.Len(t, processor.inputs, 1)
	assert.Equal(t, fetched, processor.inputs[0])
	assert.Empty(t, media.downloadKeys, "a pasted link is fetched, not downloaded from storage")
	require.Len(t, media.uploadKeys, 1)
	assertImageDstKey(t, media.uploadKeys[0], created.Slug, "webp")
	assert.Equal(t, []string{"image/webp"}, media.uploadTypes)
	assert.Equal(t, coverTestWEBP, media.uploadBody)
	assert.Empty(t, media.copySrc)
	assert.Equal(t, []string{media.uploadURL}, testsupport.PhotoURLs(created.Media.Images))
}

func TestImage_Update_ProcessorSkipsKeptImages(t *testing.T) {
	media := &fakeMediaStorage{}
	repo := testsupport.NewStubRepo()
	processor := &fakeImageProcessor{output: coverTestWEBP}
	svc := webPTestService(repo, nil, media, nil, processor)

	const slug = "image-article"
	old := []string{coverTestPublicBaseURL + "/images/" + slug + "-aaaaaaaa.jpg"}
	seedImageArticle(repo, slug, old)

	input := validInput()
	input.Images = imageInputs(old[0])

	updated, err := svc.Update(context.Background(), slug, input)

	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, old, testsupport.PhotoURLs(updated.Media.Images))
	assert.Empty(t, processor.inputs, "a kept image must not be converted")
	assert.Empty(t, media.inspectKeys)
	assert.Empty(t, media.downloadKeys)
	assert.Empty(t, media.uploadKeys)
	assert.Empty(t, media.copySrc)
	assert.Empty(t, media.deleteKeys)
}

func TestService_Create_ProcessorFailureIsFieldScopedAndWritesNothing(t *testing.T) {
	tests := []struct {
		name  string
		field string
		build func(repo *testsupport.StubRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage)
	}{
		{
			name:  "cover file",
			field: "cover",
			build: func(repo *testsupport.StubRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage) {
				storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/x.webp"}
				input := validInput()
				input.Cover = &CoverUpload{
					Body:        bytes.NewReader(fetchTestJPEG),
					Filename:    "x.jpg",
					ContentType: "image/jpeg",
					Size:        int64(len(fetchTestJPEG)),
				}

				return webPTestService(repo, storage, nil, nil, processor), input, storage, &fakeMediaStorage{}
			},
		},
		{
			name:  "pasted cover link",
			field: "cover_url",
			build: func(repo *testsupport.StubRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage) {
				storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/x.webp"}
				fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
				input := validInput()
				input.CoverURL = "https://pics.example/pasted"

				return webPTestService(repo, storage, nil, fetcher, processor), input, storage, &fakeMediaStorage{}
			},
		},
		{
			name:  "gallery image link",
			field: "images",
			build: func(repo *testsupport.StubRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage) {
				media := &fakeMediaStorage{uploadURL: coverTestPublicBaseURL + "/images/x.webp"}
				fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
				input := validInput()
				input.Images = imageInputs("https://pics.example/shot")

				return webPTestService(repo, nil, media, fetcher, processor), input, &fakeImageStorage{}, media
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			processor := &fakeImageProcessor{err: fmt.Errorf("decode: %w", imgconverter.ErrUnsupportedImage)}
			svc, input, storage, media := tt.build(repo, processor)

			created, err := svc.Create(context.Background(), input)

			requireValidationField(t, err, tt.field)
			assert.Nil(t, created)
			assert.NotEmpty(t, processor.inputs, "the failing bytes must reach the processor")
			assert.Empty(t, storage.uploadKeys, "a conversion failure must not upload a cover")
			assert.Empty(t, media.uploadKeys, "a conversion failure must not upload an image")
			assert.Empty(t, media.copySrc)
			assert.Zero(t, repo.CreateCalls, "a conversion failure must abort before the row is written")
			assert.Empty(t, repo.Items)
		})
	}
}

func TestService_Update_ProcessorFailureIsFieldScopedAndLeavesArticleUnchanged(t *testing.T) {
	const slug = "webp-article"
	tests := []struct {
		name  string
		field string
		seed  func(repo *testsupport.StubRepo)
		build func(repo *updateCountingRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage)
	}{
		{
			name:  "cover file",
			field: "cover",
			seed: func(repo *testsupport.StubRepo) {
				seedCoverArticle(repo, slug, coverTestPublicBaseURL+"/covers/old.jpg")
			},
			build: func(repo *updateCountingRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage) {
				storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/new.webp"}
				input := validInput()
				input.Cover = &CoverUpload{
					Body:        bytes.NewReader(fetchTestJPEG),
					Filename:    "x.jpg",
					ContentType: "image/jpeg",
					Size:        int64(len(fetchTestJPEG)),
				}

				return webPTestService(repo, storage, nil, nil, processor), input, storage, &fakeMediaStorage{}
			},
		},
		{
			name:  "pasted cover link",
			field: "cover_url",
			seed: func(repo *testsupport.StubRepo) {
				seedCoverArticle(repo, slug, coverTestPublicBaseURL+"/covers/old.jpg")
			},
			build: func(repo *updateCountingRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage) {
				storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/new.webp"}
				fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
				input := validInput()
				input.CoverURL = "https://pics.example/new-cover"

				return webPTestService(repo, storage, nil, fetcher, processor), input, storage, &fakeMediaStorage{}
			},
		},
		{
			name:  "gallery image link",
			field: "images",
			seed: func(repo *testsupport.StubRepo) {
				seedImageArticle(repo, slug, []string{
					coverTestPublicBaseURL + "/images/" + slug + "-aaaaaaaa.jpg",
				})
			},
			build: func(repo *updateCountingRepo, processor ImageProcessor) (*NewsService, NewsInput, *fakeImageStorage, *fakeMediaStorage) {
				media := &fakeMediaStorage{uploadURL: coverTestPublicBaseURL + "/images/new.webp"}
				fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
				input := validInput()
				input.Images = imageInputs("https://pics.example/shot")

				return webPTestService(repo, nil, media, fetcher, processor), input, &fakeImageStorage{}, media
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
			tt.seed(repo.StubRepo)
			id := seededID(repo.StubRepo, slug)
			require.NotEqual(t, uuid.Nil, id)
			before := *repo.Items[id]
			processor := &fakeImageProcessor{err: fmt.Errorf("decode: %w", imgconverter.ErrUnsupportedImage)}
			svc, input, storage, media := tt.build(repo, processor)

			updated, err := svc.Update(context.Background(), slug, input)

			requireValidationField(t, err, tt.field)
			assert.Nil(t, updated)
			assert.NotEmpty(t, processor.inputs, "the failing bytes must reach the processor")
			assert.Empty(t, storage.uploadKeys)
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, media.copySrc)
			assert.Zero(t, repo.updateCalls, "a conversion failure must not write the repository")
			assert.Equal(t, before.Media.Cover.URL, repo.Items[id].Media.Cover.URL, "the stored cover must stay unchanged")
			assert.Equal(t, testsupport.PhotoURLs(before.Media.Images), testsupport.PhotoURLs(repo.Items[id].Media.Images), "the stored images must stay unchanged")
		})
	}
}

type processorDownloadFailureCase struct {
	name        string
	downloadErr error
	check       func(t *testing.T, err error)
}

func processorDownloadFailureCases() []processorDownloadFailureCase {
	return []processorDownloadFailureCase{
		{
			name:        "object not found",
			downloadErr: errs.ErrObjectNotFound,
			check: func(t *testing.T, err error) {
				requireValidationField(t, err, "images")
			},
		},
		{
			name:        "object grew past the size cap",
			downloadErr: errs.ErrPayloadTooLarge,
			check: func(t *testing.T, err error) {
				requireValidationField(t, err, "images")
			},
		},
		{
			name:        "storage outage",
			downloadErr: errors.New("r2 is down"),
			check: func(t *testing.T, err error) {
				require.Error(t, err)
				assert.True(t, errors.Is(err, errs.ErrServiceUnavailable),
					"a download outage must surface ErrServiceUnavailable, got %v", err)
			},
		},
	}
}

func TestImage_Create_ProcessorDownloadFailureWritesNothing(t *testing.T) {
	for _, tt := range processorDownloadFailureCases() {
		t.Run(tt.name, func(t *testing.T) {
			pending := imageTestPendingKey("jpg")
			media := &fakeMediaStorage{
				inspectSize: int64(len(fetchTestJPEG)),
				inspectHead: fetchTestJPEG,
				downloadErr: tt.downloadErr,
				uploadURL:   coverTestPublicBaseURL + "/images/x.webp",
			}
			repo := testsupport.NewStubRepo()
			processor := &fakeImageProcessor{output: coverTestWEBP}
			svc := webPTestService(repo, nil, media, nil, processor)

			input := validInput()
			input.Images = imageInputs(pending)

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			tt.check(t, err)
			assert.Equal(t, []string{pending}, media.downloadKeys)
			assert.Empty(t, media.uploadKeys, "nothing may be stored when the download fails")
			assert.Empty(t, media.copySrc)
			assert.Empty(t, processor.inputs, "nothing may be converted when the download fails")
			assert.Zero(t, repo.CreateCalls)
			assert.Empty(t, repo.Items)
		})
	}
}

func TestImage_Update_ProcessorDownloadFailureKeepsArticle(t *testing.T) {
	const slug = "webp-article"
	for _, tt := range processorDownloadFailureCases() {
		t.Run(tt.name, func(t *testing.T) {
			repo := &updateCountingRepo{StubRepo: testsupport.NewStubRepo()}
			old := []string{coverTestPublicBaseURL + "/images/" + slug + "-aaaaaaaa.jpg"}
			seedImageArticle(repo.StubRepo, slug, old)
			id := seededID(repo.StubRepo, slug)
			pending := imageTestPendingKey("jpg")
			media := &fakeMediaStorage{
				inspectSize: int64(len(fetchTestJPEG)),
				inspectHead: fetchTestJPEG,
				downloadErr: tt.downloadErr,
				uploadURL:   coverTestPublicBaseURL + "/images/x.webp",
			}
			processor := &fakeImageProcessor{output: coverTestWEBP}
			svc := webPTestService(repo, nil, media, nil, processor)

			input := validInput()
			input.Images = imageInputs(pending)

			updated, err := svc.Update(context.Background(), slug, input)

			require.Error(t, err)
			assert.Nil(t, updated)
			tt.check(t, err)
			assert.Equal(t, []string{pending}, media.downloadKeys)
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, processor.inputs)
			assert.Zero(t, repo.updateCalls)
			assert.Equal(t, old, testsupport.PhotoURLs(repo.Items[id].Media.Images), "the stored images must stay untouched")
		})
	}
}

func TestVideo_Create_ProcessorNeverTouchesVideos(t *testing.T) {
	pending := videoTestPendingKey("mp4")
	media := &fakeMediaStorage{
		inspectSize: 100,
		inspectHead: videoTestMP4Head(),
		copyURL:     coverTestPublicBaseURL + "/videos/final-abcdef12.mp4",
	}
	repo := testsupport.NewStubRepo()
	processor := &fakeImageProcessor{output: coverTestWEBP}
	svc := webPTestService(repo, nil, media, nil, processor)

	input := validInput()
	input.VideoKey = pending

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.NotNil(t, created)
	require.NotNil(t, created.Media.Video)
	assert.Equal(t, models.VideoKindFile, created.Media.Video.Kind)
	assert.Equal(t, media.copyURL, created.Media.Video.URL)
	require.Len(t, media.copySrc, 1, "videos must still be copied into place")
	assert.Equal(t, pending, media.copySrc[0])
	require.Len(t, media.copyDst, 1)
	assertVideoDstKey(t, media.copyDst[0], created.Slug, "mp4")
	assert.Empty(t, processor.inputs, "a video must never be sent to the image processor")
	assert.Empty(t, media.downloadKeys)
	assert.Empty(t, media.uploadKeys)
	assert.Contains(t, media.deleteKeys, pending, "the pending video must be released after the save")
}

func TestService_Create_ProcessorClassifiesErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		validation bool
	}{
		{name: "undecodable image", err: fmt.Errorf("decode: %w", imgconverter.ErrUnsupportedImage), validation: true},
		{name: "too many pixels", err: fmt.Errorf("check: %w", imgconverter.ErrImageTooLarge), validation: true},
		{name: "encoder failure", err: errors.New("encode webp: out of memory")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/x.webp"}
			processor := &fakeImageProcessor{err: tt.err}
			svc := webPTestService(repo, storage, nil, nil, processor)
			input := validInput()
			input.Cover = &CoverUpload{
				Body:        bytes.NewReader(fetchTestJPEG),
				Filename:    "x.jpg",
				ContentType: "image/jpeg",
				Size:        int64(len(fetchTestJPEG)),
			}

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			if tt.validation {
				requireValidationField(t, err, "cover")
				assert.False(t, errors.Is(err, errs.ErrServiceUnavailable))
			} else {
				_, isValidation := errors.AsType[*errs.ValidationError](err)
				assert.False(t, isValidation, "an encoder failure is not the client's fault: %v", err)
				assert.ErrorIs(t, err, errs.ErrServiceUnavailable)
			}
			assert.Empty(t, storage.uploadKeys)
			assert.Zero(t, repo.CreateCalls)
		})
	}
}

func TestImage_Create_RejectedPendingConversionDeletesUpload(t *testing.T) {
	tests := []struct {
		name          string
		err           error
		wantField     bool
		wantDeleteKey bool
	}{
		{name: "undecodable upload is dropped", err: fmt.Errorf("decode: %w", imgconverter.ErrUnsupportedImage),
			wantField: true, wantDeleteKey: true},
		{name: "encoder failure keeps the upload", err: errors.New("encode webp: out of memory")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pending := imageTestPendingKey("jpg")
			media := &fakeMediaStorage{
				inspectSize:  int64(len(fetchTestJPEG)),
				inspectHead:  fetchTestJPEG,
				downloadData: fetchTestJPEG,
				uploadURL:    coverTestPublicBaseURL + "/images/x.webp",
			}
			repo := testsupport.NewStubRepo()
			processor := &fakeImageProcessor{err: tt.err}
			svc := webPTestService(repo, nil, media, nil, processor)
			input := validInput()
			input.Images = imageInputs(pending)

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			if tt.wantField {
				requireValidationField(t, err, "images")
			} else {
				assert.ErrorIs(t, err, errs.ErrServiceUnavailable)
			}
			if tt.wantDeleteKey {
				assert.Equal(t, []string{pending}, media.deleteKeys, "a rejected pending upload must be deleted")
			} else {
				assert.Empty(t, media.deleteKeys, "an internal failure must keep the pending upload")
			}
			assert.Empty(t, media.uploadKeys)
			assert.Zero(t, repo.CreateCalls)
		})
	}
}

// --- Image archive: stored covers and photos, listed and copied into an article ---

const (
	archiveCoverURL = coverTestPublicBaseURL + "/covers/inshyi-abcdef12.jpg"
	archivePhotoURL = coverTestPublicBaseURL + "/images/inshyi-12345678.jpg"
)

// newArchiveTestService builds a service with cover and media storage and no fetcher, so an
// archive photo can only reach the article through storage.
func newArchiveTestService(
	repo NewsRepository,
	storage ImageStorage,
	media MediaStorage,
	processor ImageProcessor,
) *NewsService {
	return newsServiceOver(repo, slog.New(&captureHandler{}), storage, media, coverTestPublicBaseURL, nil, nil, nil, processor)
}

// seedArchiveArticle stores an article with a cover and photos, created at the given time.
func seedArchiveArticle(
	repo *testsupport.StubRepo,
	slug string,
	createdAt time.Time,
	cover string,
	images ...ImageInput,
) *models.News {
	news := seedSlugArticle(repo, slug, "Новина "+slug)
	news.CreatedAt = createdAt
	news.Media.Cover.URL = cover
	news.Media.Cover.Caption = "Обкладинка " + slug
	news.Media.Cover.Author = "Фотограф " + slug
	for _, image := range images {
		news.Media.Images = append(news.Media.Images, models.Photo{URL: image.URL, Caption: image.Caption, Author: image.Author})
	}

	return news
}

func TestArchive_ListShowsStoredCoversAndPhotosNewestFirst(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newArchiveTestService(repo, &fakeImageStorage{}, &fakeMediaStorage{}, nil)
	now := time.Now().UTC()
	seedArchiveArticle(repo, "stara", now.Add(-time.Hour), coverTestPublicBaseURL+"/covers/stara-11111111.webp")
	seedArchiveArticle(repo, "nova", now, coverTestPublicBaseURL+"/covers/nova-22222222.webp",
		ImageInput{URL: coverTestPublicBaseURL + "/images/nova-33333333.webp", Caption: "Кіт на даху", Author: "Олена"},
		ImageInput{URL: "https://elsewhere.example/photo.jpg", Caption: "Чуже фото"},
	)
	seedArchiveArticle(repo, "zovnishnia", now.Add(-2*time.Hour), "https://elsewhere.example/cover.jpg")

	result, err := svc.media.ListArchiveImages(context.Background(), 1, 10, "")

	require.NoError(t, err)
	assert.False(t, result.HasMore)
	assert.Equal(t, 1, result.Page)
	assert.Equal(t, 10, result.Limit)
	require.Len(t, result.Items, 3, "links outside the storage are not in the archive")
	assert.Equal(t, coverTestPublicBaseURL+"/covers/nova-22222222.webp", result.Items[0].URL)
	assert.Equal(t, models.ArchiveKindCover, result.Items[0].Kind)
	assert.Equal(t, "Обкладинка nova", result.Items[0].Caption)
	assert.Equal(t, "Фотограф nova", result.Items[0].Author)
	assert.Equal(t, "nova", result.Items[0].NewsSlug)
	assert.Equal(t, "Новина nova", result.Items[0].NewsTitle)
	assert.Equal(t, coverTestPublicBaseURL+"/images/nova-33333333.webp", result.Items[1].URL)
	assert.Equal(t, models.ArchiveKindImage, result.Items[1].Kind)
	assert.Equal(t, "Кіт на даху", result.Items[1].Caption)
	assert.Equal(t, "Олена", result.Items[1].Author)
	assert.Equal(t, "stara", result.Items[2].NewsSlug)
	assert.Equal(t, []string{coverTestPublicBaseURL + "/"}, repo.LastArchivePrefixes)
}

func TestArchive_ListPages(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newArchiveTestService(repo, &fakeImageStorage{}, &fakeMediaStorage{}, nil)
	now := time.Now().UTC()
	for i, slug := range []string{"persha", "druha", "tretia"} {
		seedArchiveArticle(repo, slug, now.Add(-time.Duration(i)*time.Hour), coverTestPublicBaseURL+"/covers/"+slug+"-abcdef12.webp")
	}

	first, err := svc.media.ListArchiveImages(context.Background(), 1, 2, "")
	require.NoError(t, err)
	second, err := svc.media.ListArchiveImages(context.Background(), 2, 2, "")
	require.NoError(t, err)

	assert.True(t, first.HasMore)
	require.Len(t, first.Items, 2)
	assert.Equal(t, "persha", first.Items[0].NewsSlug)
	assert.False(t, second.HasMore)
	require.Len(t, second.Items, 1)
	assert.Equal(t, "tretia", second.Items[0].NewsSlug)
}

func TestArchive_ListSearchesTitleCaptionAndAuthor(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := newArchiveTestService(repo, &fakeImageStorage{}, &fakeMediaStorage{}, nil)
	now := time.Now().UTC()
	seedArchiveArticle(repo, "pro-kota", now, "",
		ImageInput{URL: coverTestPublicBaseURL + "/images/pro-kota-33333333.webp", Caption: "Кіт на даху", Author: "Олена"},
	)
	seedArchiveArticle(repo, "pro-psa", now, coverTestPublicBaseURL+"/covers/pro-psa-22222222.webp")

	tests := []struct {
		query string
		want  []string
	}{
		{query: "  кІТ ", want: []string{"pro-kota"}},
		{query: "олена", want: []string{"pro-kota"}},
		{query: "новина pro-psa", want: []string{"pro-psa"}},
		{query: "нічого", want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			result, err := svc.media.ListArchiveImages(context.Background(), 1, 10, tt.query)

			require.NoError(t, err)
			var slugs []string
			for _, item := range result.Items {
				slugs = append(slugs, item.NewsSlug)
			}
			assert.Equal(t, tt.want, slugs)
			assert.Equal(t, strings.TrimSpace(tt.query), repo.LastArchiveQuery, "the query reaches the repository trimmed")
		})
	}
}

func TestArchive_ListRejectsBadInput(t *testing.T) {
	svc := newArchiveTestService(testsupport.NewStubRepo(), &fakeImageStorage{}, &fakeMediaStorage{}, nil)
	ctx := context.Background()

	_, err := svc.media.ListArchiveImages(ctx, 1, 10, strings.Repeat("я", MaxArchiveQueryLen+1))
	requireValidationField(t, err, "q")

	_, err = svc.media.ListArchiveImages(ctx, 0, 10, "")
	assert.ErrorIs(t, err, errs.ErrInvalidInput)

	_, err = svc.media.ListArchiveImages(ctx, 1, 0, "")
	assert.ErrorIs(t, err, errs.ErrInvalidInput)

	result, err := svc.media.ListArchiveImages(ctx, 1, MaxPageLimit+50, "")
	require.NoError(t, err)
	assert.Equal(t, MaxPageLimit, result.Limit)
}

func TestArchive_ListIsEmptyWithoutStorage(t *testing.T) {
	repo := testsupport.NewStubRepo()
	seedArchiveArticle(repo, "nova", time.Now().UTC(), coverTestPublicBaseURL+"/covers/nova-22222222.webp")
	svc, _ := newTestService()
	svc.repo = repo

	result, err := svc.media.ListArchiveImages(context.Background(), 1, 10, "")

	require.NoError(t, err)
	assert.Empty(t, result.Items)
	assert.False(t, result.HasMore)
}

func TestArchive_ListReportsRepositoryFailure(t *testing.T) {
	repo := testsupport.NewStubRepo()
	repo.ListErr = errors.New("db down")
	svc := newArchiveTestService(repo, &fakeImageStorage{}, &fakeMediaStorage{}, nil)

	_, err := svc.media.ListArchiveImages(context.Background(), 1, 10, "")

	require.Error(t, err)
	assert.ErrorContains(t, err, "db down")
}

func TestArchive_CoverFromArchiveIsCopied(t *testing.T) {
	tests := []struct {
		name string
		url  string
		key  string
	}{
		{name: "another article's cover", url: archiveCoverURL, key: "covers/inshyi-abcdef12.jpg"},
		{name: "another article's photo", url: archivePhotoURL, key: "images/inshyi-12345678.jpg"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/copy.jpg"}
			media := &fakeMediaStorage{downloadData: fetchTestJPEG}
			svc := newArchiveTestService(repo, storage, media, nil)
			input := validInput()
			input.CoverURL = tt.url

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			assert.Equal(t, []string{tt.key}, media.downloadKeys, "the archive photo is read from storage")
			assert.Equal(t, []int64{MaxCoverBytes}, media.downloadMax)
			require.Len(t, storage.uploadKeys, 1, "the article gets its own copy")
			assertCoverKey(t, storage.uploadKeys[0], created.Slug, "jpg")
			assert.Equal(t, fetchTestJPEG, storage.uploadBody)
			assert.Equal(t, storage.uploadURL, created.Media.Cover.URL, "the article must not share the other article's object")
			assert.Equal(t, storage.uploadURL, repo.Items[created.ID].Media.Cover.URL)
		})
	}
}

func TestArchive_CoverCopyIsConverted(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/copy.webp"}
	media := &fakeMediaStorage{downloadData: fetchTestJPEG}
	processor := &fakeImageProcessor{output: coverTestWEBP}
	svc := newArchiveTestService(repo, storage, media, processor)
	input := validInput()
	input.CoverURL = archiveCoverURL

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, [][]byte{fetchTestJPEG}, processor.inputs)
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], created.Slug, "webp")
	assert.Equal(t, coverTestWEBP, storage.uploadBody)
}

func TestArchive_UpdateCopiesAnotherArticlesCoverAndKeepsItsOwn(t *testing.T) {
	const slug = "vlasna"
	ownURL := coverTestPublicBaseURL + "/covers/vlasna-11111111.jpg"

	t.Run("another article's cover", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedCoverArticle(repo, slug, ownURL)
		storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/vlasna-copy.jpg"}
		media := &fakeMediaStorage{downloadData: fetchTestJPEG}
		svc := newArchiveTestService(repo, storage, media, nil)
		input := validInput()
		input.CoverURL = archiveCoverURL

		updated, err := svc.Update(context.Background(), slug, input)

		require.NoError(t, err)
		assert.Equal(t, []string{"covers/inshyi-abcdef12.jpg"}, media.downloadKeys)
		assert.Equal(t, storage.uploadURL, updated.Media.Cover.URL)
		assert.Equal(t, []string{"covers/vlasna-11111111.jpg"}, storage.deleteKeys, "the replaced own cover is removed")
		assert.NotContains(t, storage.deleteKeys, "covers/inshyi-abcdef12.jpg", "the archive photo stays")
	})

	t.Run("own cover", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedCoverArticle(repo, slug, ownURL)
		storage := &fakeImageStorage{}
		media := &fakeMediaStorage{downloadData: fetchTestJPEG}
		svc := newArchiveTestService(repo, storage, media, nil)
		input := validInput()
		input.CoverURL = ownURL

		updated, err := svc.Update(context.Background(), slug, input)

		require.NoError(t, err)
		assert.Empty(t, media.downloadKeys, "the article's own cover is kept as is")
		assert.Empty(t, storage.uploadKeys)
		assert.Equal(t, ownURL, updated.Media.Cover.URL)
	})
}

func TestArchive_CoverDownloadFailure(t *testing.T) {
	tests := []struct {
		name  string
		err   error
		check func(t *testing.T, err error)
	}{
		{
			name: "photo no longer exists",
			err:  errs.ErrObjectNotFound,
			check: func(t *testing.T, err error) {
				requireValidationField(t, err, "cover_url")
			},
		},
		{
			name: "storage outage",
			err:  errors.New("r2 is down"),
			check: func(t *testing.T, err error) {
				assert.ErrorIs(t, err, errs.ErrServiceUnavailable)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/copy.jpg"}
			media := &fakeMediaStorage{downloadErr: tt.err}
			svc := newArchiveTestService(repo, storage, media, nil)
			input := validInput()
			input.CoverURL = archiveCoverURL

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			tt.check(t, err)
			assert.Empty(t, storage.uploadKeys)
			assert.Zero(t, repo.CreateCalls)
		})
	}
}

func TestArchive_PhotosFromArchiveAreCopied(t *testing.T) {
	repo := testsupport.NewStubRepo()
	media := &fakeMediaStorage{
		downloadData: fetchTestJPEG,
		uploadURL:    coverTestPublicBaseURL + "/images/copy.jpg",
	}
	svc := newArchiveTestService(repo, &fakeImageStorage{}, media, nil)
	input := validInput()
	input.Images = []ImageInput{
		{URL: archivePhotoURL, Caption: "Кіт на даху", Author: "Олена"},
		{URL: archiveCoverURL, Caption: "Обкладинка", Author: "Петро"},
	}

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, []string{"images/inshyi-12345678.jpg", "covers/inshyi-abcdef12.jpg"}, media.downloadKeys)
	require.Len(t, media.uploadKeys, 2, "each archive photo gets its own copy")
	for _, key := range media.uploadKeys {
		assertImageDstKey(t, key, created.Slug, "jpg")
	}
	assert.Empty(t, media.copySrc)
	assert.Empty(t, media.deleteKeys, "archive photos stay where they are")
	assert.Equal(t, []string{media.uploadURL, media.uploadURL}, testsupport.PhotoURLs(created.Media.Images))
	assert.Equal(t, []string{"Кіт на даху", "Обкладинка"}, testsupport.PhotoCaptions(created.Media.Images))
	assert.Equal(t, []string{"Олена", "Петро"}, testsupport.PhotoAuthors(created.Media.Images))
}

func TestArchive_UpdateCopiesPhotoOfSameSlugWithAnotherSuffix(t *testing.T) {
	const slug = "image-article"
	current := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
	other := coverTestPublicBaseURL + "/images/" + slug + "-00000000.jpg"
	repo := testsupport.NewStubRepo()
	seedImageArticle(repo, slug, []string{current})
	media := &fakeMediaStorage{downloadData: fetchTestJPEG, uploadURL: coverTestPublicBaseURL + "/images/copy.jpg"}
	svc := newArchiveTestService(repo, &fakeImageStorage{}, media, nil)
	input := validInput()
	input.Images = imageInputs(current, other)

	updated, err := svc.Update(context.Background(), slug, input)

	require.NoError(t, err)
	assert.Equal(t, []string{"images/" + slug + "-00000000.jpg"}, media.downloadKeys)
	assert.Equal(t, []string{current, media.uploadURL}, testsupport.PhotoURLs(updated.Media.Images))
	assert.Empty(t, media.deleteKeys)
}

func TestArchive_PhotoDownloadFailure(t *testing.T) {
	tests := []struct {
		name  string
		err   error
		check func(t *testing.T, err error)
	}{
		{
			name: "photo no longer exists",
			err:  errs.ErrObjectNotFound,
			check: func(t *testing.T, err error) {
				requireValidationField(t, err, "images")
			},
		},
		{
			name: "photo over the size cap",
			err:  errs.ErrPayloadTooLarge,
			check: func(t *testing.T, err error) {
				requireValidationField(t, err, "images")
			},
		},
		{
			name: "storage outage",
			err:  errors.New("r2 is down"),
			check: func(t *testing.T, err error) {
				assert.ErrorIs(t, err, errs.ErrServiceUnavailable)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			media := &fakeMediaStorage{downloadErr: tt.err, uploadURL: coverTestPublicBaseURL + "/images/copy.jpg"}
			svc := newArchiveTestService(repo, &fakeImageStorage{}, media, nil)
			input := validInput()
			input.Images = imageInputs(archivePhotoURL)

			created, err := svc.Create(context.Background(), input)

			require.Error(t, err)
			assert.Nil(t, created)
			tt.check(t, err)
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, media.deleteKeys, "a failed copy must not touch the archive photo")
			assert.Zero(t, repo.CreateCalls)
		})
	}
}

// --- Image file names: the editor names the stored cover and photo files ---

// namedTestService builds a service with cover and media storage, a fetcher returning a JPEG and no
// processor, so stored files keep the .jpg extension of what came in.
func namedTestService(repo NewsRepository, storage *fakeImageStorage, media *fakeMediaStorage) *NewsService {
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}

	return newsServiceOver(repo, slog.New(&captureHandler{}), storage, media, coverTestPublicBaseURL, fetcher, nil, nil, nil)
}

func TestFileName_CoverIsStoredUnderTheTypedName(t *testing.T) {
	tests := []struct {
		name  string
		typed string
		key   string
	}{
		{name: "cyrillic with spaces kept as typed", typed: "Кіт на даху", key: "covers/Кіт на даху.jpg"},
		{name: "surrounding spaces trimmed", typed: "  Кіт  ", key: "covers/Кіт.jpg"},
		{name: "typed extension dropped", typed: "kit.JPEG", key: "covers/kit.jpg"},
		{name: "another typed extension dropped", typed: "kit.webp", key: "covers/kit.jpg"},
		{name: "inner dots kept", typed: "v1.2 фінал", key: "covers/v1.2 фінал.jpg"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/named.jpg"}
			svc := namedTestService(repo, storage, &fakeMediaStorage{})
			input := validInput()
			input.CoverURL = "https://elsewhere.example/cat.jpg"
			input.CoverFileName = tt.typed

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			assert.Equal(t, []string{tt.key}, storage.uploadKeys)
			assert.Equal(t, storage.uploadURL, created.Media.Cover.URL)
		})
	}
}

func TestFileName_EmptyNameKeepsTheAutomaticCoverKey(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/auto.jpg"}
	svc := namedTestService(repo, storage, &fakeMediaStorage{})
	input := validInput()
	input.CoverURL = "https://elsewhere.example/cat.jpg"
	input.CoverFileName = "   "

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.Len(t, storage.uploadKeys, 1)
	assertCoverKey(t, storage.uploadKeys[0], created.Slug, "jpg")
}

func TestFileName_TakenCoverNameGetsANumber(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeImageStorage{
		uploadURL: coverTestPublicBaseURL + "/covers/named.jpg",
		taken:     map[string]bool{"covers/Кіт.jpg": true, "covers/Кіт-2.jpg": true},
	}
	svc := namedTestService(repo, storage, &fakeMediaStorage{})
	input := validInput()
	input.CoverURL = "https://elsewhere.example/cat.jpg"
	input.CoverFileName = "Кіт"

	_, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, []string{"covers/Кіт.jpg", "covers/Кіт-2.jpg", "covers/Кіт-3.jpg"}, storage.uploadKeys,
		"another article's file is never overwritten")
	assert.Empty(t, storage.deleteKeys)
}

func TestFileName_EveryNumberTakenIsAFieldError(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeImageStorage{uploadErr: fmt.Errorf("object exists: %w", errs.ErrConflict)}
	svc := namedTestService(repo, storage, &fakeMediaStorage{})
	input := validInput()
	input.CoverURL = "https://elsewhere.example/cat.jpg"
	input.CoverFileName = "Кіт"

	created, err := svc.Create(context.Background(), input)

	require.Error(t, err)
	assert.Nil(t, created)
	requireValidationField(t, err, "cover_file_name")
	assert.NotErrorIs(t, err, errs.ErrConflict, "a taken file name must not read as a taken article link")
	assert.Len(t, storage.uploadKeys, MaxFileNameAttempts)
	assert.Empty(t, repo.Items, "the half-created article is removed")
}

func TestFileName_InvalidNamesAreRejectedBeforeStorage(t *testing.T) {
	tests := []struct {
		name  string
		typed string
	}{
		{name: "slash", typed: "a/b"},
		{name: "backslash", typed: `a\b`},
		{name: "question mark", typed: "a?b"},
		{name: "hash", typed: "a#b"},
		{name: "percent", typed: "50%"},
		{name: "quote", typed: `a"b`},
		{name: "angle brackets", typed: "a<b>"},
		{name: "pipe", typed: "a|b"},
		{name: "star", typed: "a*b"},
		{name: "control character", typed: "a\tb"},
		{name: "double dot", typed: "a..b"},
		{name: "leading dot", typed: ".hidden"},
		{name: "only an extension", typed: ".jpg"},
		{name: "too long", typed: strings.Repeat("я", MaxFileNameLen+1)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/x.jpg"}
			media := &fakeMediaStorage{uploadURL: coverTestPublicBaseURL + "/images/x.jpg"}
			svc := namedTestService(repo, storage, media)

			cover := validInput()
			cover.CoverURL = "https://elsewhere.example/cat.jpg"
			cover.CoverFileName = tt.typed
			_, err := svc.Create(context.Background(), cover)
			requireValidationField(t, err, "cover_file_name")

			photo := validInput()
			photo.Images = []ImageInput{{URL: "https://elsewhere.example/cat.jpg", FileName: tt.typed}}
			_, err = svc.Create(context.Background(), photo)
			requireValidationField(t, err, "images")

			assert.Empty(t, storage.uploadKeys)
			assert.Empty(t, media.uploadKeys)
			assert.Zero(t, repo.CreateCalls)
		})
	}
}

func TestFileName_LongestNameIsAccepted(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/x.jpg"}
	svc := namedTestService(repo, storage, &fakeMediaStorage{})
	input := validInput()
	input.CoverURL = "https://elsewhere.example/cat.jpg"
	input.CoverFileName = strings.Repeat("я", MaxFileNameLen)

	_, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, []string{"covers/" + strings.Repeat("я", MaxFileNameLen) + ".jpg"}, storage.uploadKeys)
}

func TestFileName_PhotosAreStoredUnderTheirNames(t *testing.T) {
	repo := testsupport.NewStubRepo()
	media := &fakeMediaStorage{
		uploadURL:    coverTestPublicBaseURL + "/images/named.jpg",
		inspectSize:  int64(len(fetchTestJPEG)),
		inspectHead:  fetchTestJPEG,
		downloadData: fetchTestJPEG,
	}
	svc := namedTestService(repo, &fakeImageStorage{}, media)
	input := validInput()
	input.Images = []ImageInput{
		{URL: imageTestPendingKey("jpg"), FileName: "Кіт на даху"},
		{URL: "https://elsewhere.example/cat.jpg", FileName: "Кіт на даху"},
		{URL: "https://elsewhere.example/dog.jpg"},
	}

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	require.Len(t, media.uploadKeys, 4)
	assert.Equal(t, "images/Кіт на даху.jpg", media.uploadKeys[0], "a named upload is stored from its bytes")
	assert.Equal(t, []string{"images/Кіт на даху.jpg", "images/Кіт на даху-2.jpg"}, media.uploadKeys[1:3],
		"the same name twice in one article is numbered")
	assertImageDstKey(t, media.uploadKeys[3], created.Slug, "jpg")
	assert.Empty(t, media.copySrc, "a named upload is never copied over an existing object")
	assert.Equal(t, []string{imageTestPendingKey("jpg")}, media.downloadKeys)
	assert.Contains(t, media.deleteKeys, imageTestPendingKey("jpg"), "the pending upload is released")
}

func TestFileName_PhotoNamesAreConverted(t *testing.T) {
	repo := testsupport.NewStubRepo()
	media := &fakeMediaStorage{
		uploadURL:    coverTestPublicBaseURL + "/images/named.webp",
		inspectSize:  int64(len(fetchTestJPEG)),
		inspectHead:  fetchTestJPEG,
		downloadData: fetchTestJPEG,
	}
	svc := webPTestService(repo, &fakeImageStorage{}, media, nil, &fakeImageProcessor{output: coverTestWEBP})
	input := validInput()
	input.Images = []ImageInput{{URL: imageTestPendingKey("jpg"), FileName: "Кіт.png"}}

	_, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.Equal(t, []string{"images/Кіт.webp"}, media.uploadKeys)
}

func TestFileName_RenamingAStoredPhotoMovesIt(t *testing.T) {
	const slug = "image-article"
	current := coverTestPublicBaseURL + "/images/" + slug + "-abcdef12.jpg"
	other := coverTestPublicBaseURL + "/images/" + slug + "-12345678.jpg"
	repo := testsupport.NewStubRepo()
	seedImageArticle(repo, slug, []string{current, other})
	media := &fakeMediaStorage{downloadData: fetchTestJPEG, uploadURL: coverTestPublicBaseURL + "/images/renamed.jpg"}
	svc := namedTestService(repo, &fakeImageStorage{}, media)
	input := validInput()
	input.Images = []ImageInput{
		{URL: current, FileName: "Новий кадр", Caption: "Підпис"},
		{URL: other, FileName: slug + "-12345678"},
	}

	updated, err := svc.Update(context.Background(), slug, input)

	require.NoError(t, err)
	assert.Equal(t, []string{"images/" + slug + "-abcdef12.jpg"}, media.downloadKeys, "only the renamed photo is read")
	assert.Equal(t, []string{"images/Новий кадр.jpg"}, media.uploadKeys)
	assert.Equal(t, []string{media.uploadURL, other}, testsupport.PhotoURLs(updated.Media.Images))
	assert.Equal(t, []string{"Підпис", ""}, testsupport.PhotoCaptions(updated.Media.Images))
	assert.Equal(t, []string{"images/" + slug + "-abcdef12.jpg"}, media.deleteKeys, "the old file is removed after the save")
}

func TestFileName_StoredNamedPhotoIsRecognisedByItsEscapedURL(t *testing.T) {
	const slug = "image-article"
	named := coverTestPublicBaseURL + "/images/%D0%9A%D1%96%D1%82%20%D0%BD%D0%B0%20%D0%B4%D0%B0%D1%85%D1%83.jpg"

	t.Run("same name keeps the file", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedImageArticle(repo, slug, []string{named})
		media := &fakeMediaStorage{downloadData: fetchTestJPEG}
		svc := namedTestService(repo, &fakeImageStorage{}, media)
		input := validInput()
		input.Images = []ImageInput{{URL: named, FileName: "Кіт на даху"}}

		updated, err := svc.Update(context.Background(), slug, input)

		require.NoError(t, err)
		assert.Empty(t, media.downloadKeys)
		assert.Empty(t, media.uploadKeys)
		assert.Equal(t, []string{named}, testsupport.PhotoURLs(updated.Media.Images))
	})

	t.Run("a dropped photo is deleted by its key", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedImageArticle(repo, slug, []string{named})
		media := &fakeMediaStorage{}
		svc := namedTestService(repo, &fakeImageStorage{}, media)
		input := validInput()
		input.Images = []ImageInput{}

		_, err := svc.Update(context.Background(), slug, input)

		require.NoError(t, err)
		assert.Equal(t, []string{"images/Кіт на даху.jpg"}, media.deleteKeys)
	})

	t.Run("another article's named photo is copied from its key", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		media := &fakeMediaStorage{downloadData: fetchTestJPEG, uploadURL: coverTestPublicBaseURL + "/images/copy.jpg"}
		svc := namedTestService(repo, &fakeImageStorage{}, media)
		input := validInput()
		input.Images = []ImageInput{{URL: named}}

		_, err := svc.Create(context.Background(), input)

		require.NoError(t, err)
		assert.Equal(t, []string{"images/Кіт на даху.jpg"}, media.downloadKeys)
	})
}

func TestFileName_RenamingTheOwnCoverMovesIt(t *testing.T) {
	const slug = "vlasna"
	ownURL := coverTestPublicBaseURL + "/covers/vlasna-11111111.jpg"

	t.Run("new name", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedCoverArticle(repo, slug, ownURL)
		storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/renamed.jpg"}
		media := &fakeMediaStorage{downloadData: fetchTestJPEG}
		svc := namedTestService(repo, storage, media)
		input := validInput()
		input.CoverURL = ownURL
		input.CoverFileName = "Обкладинка"

		updated, err := svc.Update(context.Background(), slug, input)

		require.NoError(t, err)
		assert.Equal(t, []string{"covers/vlasna-11111111.jpg"}, media.downloadKeys)
		assert.Equal(t, []string{"covers/Обкладинка.jpg"}, storage.uploadKeys)
		assert.Equal(t, storage.uploadURL, updated.Media.Cover.URL)
		assert.Equal(t, []string{"covers/vlasna-11111111.jpg"}, storage.deleteKeys)
	})

	t.Run("same name", func(t *testing.T) {
		repo := testsupport.NewStubRepo()
		seedCoverArticle(repo, slug, ownURL)
		storage := &fakeImageStorage{}
		media := &fakeMediaStorage{downloadData: fetchTestJPEG}
		svc := namedTestService(repo, storage, media)
		input := validInput()
		input.CoverURL = ownURL
		input.CoverFileName = "vlasna-11111111"

		updated, err := svc.Update(context.Background(), slug, input)

		require.NoError(t, err)
		assert.Empty(t, media.downloadKeys)
		assert.Empty(t, storage.uploadKeys)
		assert.Equal(t, ownURL, updated.Media.Cover.URL)
	})

	t.Run("escaped own cover is replaced by its key", func(t *testing.T) {
		named := coverTestPublicBaseURL + "/covers/%D0%9A%D1%96%D1%82.jpg"
		repo := testsupport.NewStubRepo()
		seedCoverArticle(repo, slug, named)
		storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/new.jpg"}
		svc := namedTestService(repo, storage, &fakeMediaStorage{})
		input := validInput()
		input.CoverURL = "https://elsewhere.example/new.jpg"

		_, err := svc.Update(context.Background(), slug, input)

		require.NoError(t, err)
		assert.Equal(t, []string{"covers/Кіт.jpg"}, storage.deleteKeys)
	})
}

func TestFileName_ExternalCoverKeptAsIsIgnoresTheName(t *testing.T) {
	const slug = "zovnishnia"
	external := "https://elsewhere.example/cover.jpg"
	repo := testsupport.NewStubRepo()
	seedCoverArticle(repo, slug, external)
	storage := &fakeImageStorage{}
	media := &fakeMediaStorage{}
	svc := namedTestService(repo, storage, media)
	input := validInput()
	input.CoverURL = external
	input.CoverFileName = "Обкладинка"

	updated, err := svc.Update(context.Background(), slug, input)

	require.NoError(t, err)
	assert.Empty(t, storage.uploadKeys)
	assert.Empty(t, media.downloadKeys)
	assert.Equal(t, external, updated.Media.Cover.URL)
}

// --- Cover is cropped (ToWebP), article photos are fitted whole (FitToWebP) ---

func TestImage_Create_CoverIsCroppedAndGalleryPhotosAreFitted(t *testing.T) {
	fitted := append(append([]byte(nil), coverTestWEBP...), 'F')
	pending := imageTestPendingKey("jpg")
	linked := append([]byte(nil), fetchTestPNG...)

	tests := []struct {
		name    string
		image   string
		wantFit []byte
	}{
		{name: "pending upload", image: pending, wantFit: fetchTestJPEG},
		{name: "pasted link", image: "https://pics.example/shot", wantFit: linked},
		{name: "archive photo", image: archivePhotoURL, wantFit: fetchTestJPEG},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uploaded := append(append([]byte(nil), fetchTestJPEG...), 'C')
			storage := &fakeImageStorage{uploadURL: coverTestPublicBaseURL + "/covers/c.webp"}
			media := &fakeMediaStorage{
				inspectSize:  int64(len(fetchTestJPEG)),
				inspectHead:  fetchTestJPEG,
				downloadData: fetchTestJPEG,
				uploadURL:    coverTestPublicBaseURL + "/images/p.webp",
			}
			fetcher := &fakeFetcher{data: linked, mime: "image/png"}
			processor := &fakeImageProcessor{output: coverTestWEBP, fitOutput: fitted}
			svc := webPTestService(testsupport.NewStubRepo(), storage, media, fetcher, processor)
			input := validInput()
			input.Cover = &CoverUpload{
				Body:        bytes.NewReader(uploaded),
				Filename:    "cover.jpg",
				ContentType: "image/jpeg",
				Size:        int64(len(uploaded)),
			}
			input.Images = imageInputs(tt.image)

			_, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			assert.Equal(t, [][]byte{uploaded}, processor.coverInputs, "only the cover is cropped")
			assert.Equal(t, [][]byte{tt.wantFit}, processor.fitInputs, "the article photo is fitted, not cropped")
			assert.Equal(t, coverTestWEBP, storage.uploadBody)
			assert.Equal(t, fitted, media.uploadBody)
		})
	}
}

// --- One storage made of two fakes ---

// splitStorage is one storage made of two fakes, so a test can watch covers apart from the
// other files.
type splitStorage struct {
	MediaStorage
	covers ImageStorage
}

func (s splitStorage) Upload(ctx context.Context, key string, body io.Reader, contentType string) (string, error) {
	if strings.HasPrefix(key, coverKeyPrefix) {
		return s.covers.Upload(ctx, key, body, contentType)
	}

	return s.MediaStorage.Upload(ctx, key, body, contentType)
}

func (s splitStorage) Delete(ctx context.Context, key string) error {
	if strings.HasPrefix(key, coverKeyPrefix) {
		return s.covers.Delete(ctx, key)
	}

	return s.MediaStorage.Delete(ctx, key)
}

// newsServiceOver builds a NewsService whose media keep covers in covers and the rest in files;
// either may be nil, and both nil mean no storage. repo also keeps the archive when it can.
func newsServiceOver(
	repo NewsRepository,
	logger *slog.Logger,
	covers ImageStorage,
	files MediaStorage,
	publicBaseURL string,
	fetcher ImageFetcher,
	translations NewsTranslationStore,
	notifier TranslationNotifier,
	processor ImageProcessor,
	opts ...MediaOption,
) *NewsService {
	storage := files
	if covers != nil {
		if files == nil {
			files = &fakeMediaStorage{}
		}
		storage = splitStorage{MediaStorage: files, covers: covers}
	}
	archive, _ := repo.(ArchiveRepository)
	media := NewMediaService(archive, logger, storage, publicBaseURL, fetcher, processor, opts...)

	return NewNewsService(repo, logger, media, translations, notifier)
}

// --- Image types ---

// TestImageMIMEForExt_MapsSupportedExtensions pins the case-insensitive extension
// table and that unsupported or empty extensions are rejected.
func TestImageMIMEForExt_MapsSupportedExtensions(t *testing.T) {
	tests := []struct {
		name string
		ext  string
		want string
		ok   bool
	}{
		{name: "jpg", ext: "jpg", want: "image/jpeg", ok: true},
		{name: "uppercase JPG", ext: "JPG", want: "image/jpeg", ok: true},
		{name: "jpeg", ext: "jpeg", want: "image/jpeg", ok: true},
		{name: "mixed case Jpeg", ext: "Jpeg", want: "image/jpeg", ok: true},
		{name: "png", ext: "png", want: "image/png", ok: true},
		{name: "uppercase PNG", ext: "PNG", want: "image/png", ok: true},
		{name: "webp", ext: "webp", want: "image/webp", ok: true},
		{name: "uppercase WEBP", ext: "WEBP", want: "image/webp", ok: true},
		{name: "gif", ext: "gif", want: "image/gif", ok: true},
		{name: "uppercase GIF", ext: "GIF", want: "image/gif", ok: true},
		{name: "svg unsupported", ext: "svg", ok: false},
		{name: "bmp unsupported", ext: "bmp", ok: false},
		{name: "empty unsupported", ext: "", ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ImageMIMEForExt(tt.ext)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestImageExtForMIME_MapsSupportedTypes pins the reverse table from sniffed MIME
// onto the canonical key extension, and that non-image types are rejected.
func TestImageExtForMIME_MapsSupportedTypes(t *testing.T) {
	tests := []struct {
		name string
		mime string
		want string
		ok   bool
	}{
		{name: "jpeg", mime: "image/jpeg", want: "jpg", ok: true},
		{name: "png", mime: "image/png", want: "png", ok: true},
		{name: "webp", mime: "image/webp", want: "webp", ok: true},
		{name: "gif", mime: "image/gif", want: "gif", ok: true},
		{name: "svg unsupported", mime: "image/svg+xml", ok: false},
		{name: "plain text unsupported", mime: "text/plain", ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := imageExtForMIME(tt.mime)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

// --- Photos kept by the server ---

// serverTestBaseURL is the address of photos kept by the site's own server.
const serverTestBaseURL = "https://mandat.example/media"

func serverMediaService(repo NewsRepository, storage ImageStorage, media MediaStorage, fetcher ImageFetcher) *NewsService {
	return newsServiceOver(repo, slog.New(&captureHandler{}), storage, media, coverTestPublicBaseURL, fetcher,
		nil, nil, nil, WithServerMedia(serverTestBaseURL))
}

// prefixRecordingRepo records the URL prefixes of an archive listing.
type prefixRecordingRepo struct {
	*testsupport.StubRepo
	prefixes []string
}

func (r *prefixRecordingRepo) ListArchiveImages(
	_ context.Context,
	urlPrefixes []string,
	_ string,
	_ int,
	_ int,
) ([]*models.ArchiveImage, error) {
	r.prefixes = urlPrefixes

	return nil, nil
}

func TestServerMedia_UpdateKeepsOwnPhotos(t *testing.T) {
	const slug = "vlasna"
	cover := serverTestBaseURL + "/covers/vlasna-11111111.jpg"
	photo := serverTestBaseURL + "/images/vlasna-22222222.jpg"
	repo := testsupport.NewStubRepo()
	seeded := seedImageArticle(repo, slug, []string{photo})
	seeded.Media.Cover.URL = cover
	storage, media := &fakeImageStorage{}, &fakeMediaStorage{}
	svc := serverMediaService(repo, storage, media, &fakeFetcher{err: errors.New("must not fetch")})
	input := validInput()
	input.CoverURL = cover
	input.Images = imageInputs(photo)

	updated, err := svc.Update(context.Background(), slug, input)

	require.NoError(t, err)
	assert.Equal(t, cover, updated.Media.Cover.URL)
	assert.Equal(t, []string{photo}, testsupport.PhotoURLs(updated.Media.Images))
	assert.Empty(t, media.downloadKeys)
	assert.Empty(t, media.uploadKeys)
	assert.Empty(t, media.deleteKeys)
	assert.Empty(t, storage.uploadKeys)
	assert.Empty(t, storage.deleteKeys)
}

func TestServerMedia_RenamesOwnPhotoAndCover(t *testing.T) {
	const slug = "vlasna"
	cover := serverTestBaseURL + "/covers/vlasna-11111111.jpg"
	photo := serverTestBaseURL + "/images/vlasna-22222222.jpg"
	repo := testsupport.NewStubRepo()
	seeded := seedImageArticle(repo, slug, []string{photo})
	seeded.Media.Cover.URL = cover
	storage := &fakeImageStorage{echoBase: coverTestPublicBaseURL}
	media := &fakeMediaStorage{downloadData: fetchTestJPEG, echoBase: coverTestPublicBaseURL}
	svc := serverMediaService(repo, storage, media, nil)
	input := validInput()
	input.CoverURL = cover
	input.CoverFileName = "Нова обкладинка"
	input.Images = []ImageInput{{URL: photo, FileName: "Новий кадр"}}

	updated, err := svc.Update(context.Background(), slug, input)

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"covers/vlasna-11111111.jpg", "images/vlasna-22222222.jpg"}, media.downloadKeys)
	assert.Equal(t, []string{"covers/Нова обкладинка.jpg"}, storage.uploadKeys)
	assert.Equal(t, []string{"covers/vlasna-11111111.jpg"}, storage.deleteKeys)
	assert.Equal(t, []string{"images/Новий кадр.jpg"}, media.uploadKeys)
	assert.Equal(t, []string{"images/vlasna-22222222.jpg"}, media.deleteKeys)
	assert.Equal(t, []string{coverTestPublicBaseURL + "/images/Новий кадр.jpg"}, testsupport.PhotoURLs(updated.Media.Images))
}

func TestServerMedia_ReplacedCoverAndDroppedPhotoAreDeleted(t *testing.T) {
	const slug = "vlasna"
	repo := testsupport.NewStubRepo()
	seeded := seedImageArticle(repo, slug, []string{serverTestBaseURL + "/images/vlasna-22222222.jpg"})
	seeded.Media.Cover.URL = serverTestBaseURL + "/covers/vlasna-11111111.jpg"
	storage := &fakeImageStorage{echoBase: coverTestPublicBaseURL}
	media := &fakeMediaStorage{}
	svc := serverMediaService(repo, storage, media, nil)
	input := validInput()
	input.Images = []ImageInput{}
	input.Cover = &CoverUpload{Body: bytes.NewReader(fetchTestPNG), Filename: "new.png"}

	_, err := svc.Update(context.Background(), slug, input)

	require.NoError(t, err)
	assert.Equal(t, []string{"covers/vlasna-11111111.jpg"}, storage.deleteKeys)
	assert.Equal(t, []string{"images/vlasna-22222222.jpg"}, media.deleteKeys)
}

func TestServerMedia_AnotherArticlesPhotosAreCopied(t *testing.T) {
	repo := testsupport.NewStubRepo()
	storage := &fakeImageStorage{echoBase: coverTestPublicBaseURL}
	media := &fakeMediaStorage{downloadData: fetchTestJPEG, echoBase: coverTestPublicBaseURL}
	svc := serverMediaService(repo, storage, media, &fakeFetcher{err: errors.New("must not fetch")})
	input := validInput()
	input.CoverURL = serverTestBaseURL + "/covers/inshyi-abcdef12.jpg"
	input.Images = imageInputs(serverTestBaseURL + "/images/inshyi-12345678.jpg")

	created, err := svc.Create(context.Background(), input)

	require.NoError(t, err)
	assert.ElementsMatch(t,
		[]string{"covers/inshyi-abcdef12.jpg", "images/inshyi-12345678.jpg"}, media.downloadKeys)
	require.Len(t, storage.uploadKeys, 1)
	require.Len(t, media.uploadKeys, 1)
	assert.Equal(t, coverTestPublicBaseURL+"/"+storage.uploadKeys[0], created.Media.Cover.URL)
	assert.Equal(t, []string{coverTestPublicBaseURL + "/" + media.uploadKeys[0]}, testsupport.PhotoURLs(created.Media.Images))
	assert.Empty(t, media.deleteKeys)
}

func TestServerMedia_DeleteRemovesOwnPhotos(t *testing.T) {
	repo := testsupport.NewStubRepo()
	seeded := seedImageArticle(repo, "vlasna", []string{serverTestBaseURL + "/images/vlasna-22222222.jpg"})
	seeded.Media.Cover.URL = serverTestBaseURL + "/covers/vlasna-11111111.jpg"
	storage, media := &fakeImageStorage{}, &fakeMediaStorage{}

	require.NoError(t, serverMediaService(repo, storage, media, nil).Delete(context.Background(), seeded.Slug))

	assert.Equal(t, []string{"covers/vlasna-11111111.jpg"}, storage.deleteKeys)
	assert.Equal(t, []string{"images/vlasna-22222222.jpg"}, media.deleteKeys)
}

func TestServerMedia_AnotherHostsMediaIsNotOurs(t *testing.T) {
	repo := testsupport.NewStubRepo()
	seeded := seedImageArticle(repo, "vlasna", []string{"https://other.example/media/images/vlasna-22222222.jpg"})
	seeded.Media.Cover.URL = "https://other.example/media/covers/vlasna-11111111.jpg"
	storage, media := &fakeImageStorage{}, &fakeMediaStorage{}

	require.NoError(t, serverMediaService(repo, storage, media, nil).Delete(context.Background(), seeded.Slug))

	assert.Empty(t, storage.deleteKeys)
	assert.Empty(t, media.deleteKeys)
}

func TestServerMedia_RollbackDeletesTheKeyOfTheReturnedURL(t *testing.T) {
	// The storage kept the files under other keys than the ones it was given.
	coverURL := serverTestBaseURL + "/covers/" + url.PathEscape("Кіт-0a1b2c3d.jpg")
	imageURL := serverTestBaseURL + "/images/kit-4e5f6a7b.jpg"
	copyURL := serverTestBaseURL + "/images/copy-8c9d0e1f.jpg"
	repo := testsupport.NewStubRepo()
	repo.UpdateErr = errors.New("database is down")
	storage := &fakeImageStorage{uploadURL: coverURL}
	media := &fakeMediaStorage{
		inspectSize: 100, inspectHead: fetchTestJPEG, uploadURL: imageURL, copyURL: copyURL,
	}
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	input := validInput()
	input.Cover = &CoverUpload{Body: bytes.NewReader(fetchTestJPEG), Filename: "a.jpg"}
	input.Images = imageInputs(imageTestPendingKey("jpg"), "https://pics.example/shot")

	_, err := serverMediaService(repo, storage, media, fetcher).Create(context.Background(), input)

	require.Error(t, err)
	assert.Equal(t, []string{"covers/Кіт-0a1b2c3d.jpg"}, storage.deleteKeys)
	assert.ElementsMatch(t, []string{"images/copy-8c9d0e1f.jpg", "images/kit-4e5f6a7b.jpg"}, media.deleteKeys)
}

func TestServerMedia_ArchiveListsBothAddresses(t *testing.T) {
	cloud := coverTestPublicBaseURL + "/"
	tests := []struct {
		name string
		opts []MediaOption
		want []string
	}{
		{name: "with server media", opts: []MediaOption{WithServerMedia(serverTestBaseURL)},
			want: []string{cloud, serverTestBaseURL + "/"}},
		{name: "without it", want: []string{cloud}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &prefixRecordingRepo{StubRepo: testsupport.NewStubRepo()}
			svc := newsServiceOver(repo, slog.New(&captureHandler{}), &fakeImageStorage{}, &fakeMediaStorage{},
				coverTestPublicBaseURL, nil, nil, nil, nil, tt.opts...)

			_, err := svc.media.ListArchiveImages(context.Background(), 1, 10, "")

			require.NoError(t, err)
			assert.ElementsMatch(t, tt.want, repo.prefixes)
		})
	}
}

// --- Card images kept by the server ---

func serverMediaAdService(repo AdFormatRepository, storage ImageStorage) *AdFormatService {
	return NewAdFormatService(repo, slog.New(&captureHandler{}), storage, coverTestPublicBaseURL,
		WithAdServerMedia(serverTestBaseURL))
}

func TestAdServerMedia_ReplaceAndDeleteRemoveTheOwnImage(t *testing.T) {
	old := serverTestBaseURL + "/ad-formats/old-12345678.png"

	t.Run("replaced", func(t *testing.T) {
		repo := newFakeAdFormatRepo()
		card := seedAdFormat(repo, "Назва", old)
		storage := &fakeImageStorage{echoBase: coverTestPublicBaseURL}
		input := validAdFormatInput()
		input.Image = validAdFormatImage("b.png", fetchTestPNG)

		_, err := serverMediaAdService(repo, storage).Update(context.Background(), card.ID, input)

		require.NoError(t, err)
		assert.Equal(t, []string{"ad-formats/old-12345678.png"}, storage.deleteKeys)
	})

	t.Run("card deleted", func(t *testing.T) {
		repo := newFakeAdFormatRepo()
		card := seedAdFormat(repo, "Назва", old)
		storage := &fakeImageStorage{}

		require.NoError(t, serverMediaAdService(repo, storage).Delete(context.Background(), card.ID))

		assert.Equal(t, []string{"ad-formats/old-12345678.png"}, storage.deleteKeys)
	})

	t.Run("another host is left alone", func(t *testing.T) {
		repo := newFakeAdFormatRepo()
		card := seedAdFormat(repo, "Назва", "https://other.example/media/ad-formats/old-12345678.png")
		storage := &fakeImageStorage{}

		require.NoError(t, serverMediaAdService(repo, storage).Delete(context.Background(), card.ID))

		assert.Empty(t, storage.deleteKeys)
	})
}

func TestAdServerMedia_RollbackDeletesTheKeyOfTheReturnedURL(t *testing.T) {
	repo := newFakeAdFormatRepo()
	repo.updateErr = errors.New("database is down")
	storage := &fakeImageStorage{uploadURL: serverTestBaseURL + "/ad-formats/new-4e5f6a7b.png"}
	input := validAdFormatInput()
	input.Image = validAdFormatImage("a.png", fetchTestPNG)

	_, err := serverMediaAdService(repo, storage).Create(context.Background(), input)

	require.Error(t, err)
	assert.Equal(t, []string{"ad-formats/new-4e5f6a7b.png"}, storage.deleteKeys)
}

// --- UploadImage: the photo sent through the server ---

func uploadImageInput(filename string, data []byte) CoverUpload {
	return CoverUpload{Body: bytes.NewReader(data), Filename: filename, Size: int64(len(data))}
}

func TestUploadImage_StoresAPendingPhoto(t *testing.T) {
	tests := []struct {
		name     string
		base     string
		onServer bool
	}{
		{name: "in the cloud", base: coverTestPublicBaseURL},
		{name: "kept by the server", base: serverTestBaseURL, onServer: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{echoBase: tt.base}
			svc := serverMediaService(testsupport.NewStubRepo(), media, media, nil)

			got, err := svc.media.UploadImage(context.Background(), uploadImageInput("Кіт.JPG", fetchTestJPEG))

			require.NoError(t, err)
			assert.Regexp(t, `^pending/images/[0-9a-f]{32}\.jpg$`, got.Key)
			assert.Equal(t, tt.onServer, got.OnServer)
			assert.Equal(t, []string{got.Key}, media.uploadKeys)
			assert.Equal(t, []string{"image/jpeg"}, media.uploadTypes)
			assert.Equal(t, fetchTestJPEG, media.uploadBody)
		})
	}
}

func TestUploadImage_Failures(t *testing.T) {
	big := append(append([]byte{}, fetchTestJPEG...), make([]byte, MaxCoverBytes)...)
	tests := []struct {
		name     string
		filename string
		data     []byte
		storeErr error
		want     error
	}{
		{name: "wrong type", filename: "a.txt", data: []byte(strings.Repeat("a", 20)), want: errs.ErrInvalidInput},
		{name: "too large", filename: "a.jpg", data: big, want: errs.ErrPayloadTooLarge},
		{name: "storage failure", filename: "a.jpg", data: fetchTestJPEG, storeErr: errors.New("db down"),
			want: errs.ErrServiceUnavailable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{uploadErr: tt.storeErr, echoBase: coverTestPublicBaseURL}
			svc := serverMediaService(testsupport.NewStubRepo(), media, media, nil)

			got, err := svc.media.UploadImage(context.Background(), uploadImageInput(tt.filename, tt.data))

			require.ErrorIs(t, err, tt.want)
			assert.Nil(t, got)
			if tt.storeErr == nil {
				assert.Empty(t, media.uploadKeys)
			}
		})
	}
}

func TestUploadImage_TypeComesFromTheBytes(t *testing.T) {
	for _, filename := range []string{"photo.jfif", "photo", "photo.png", ""} {
		t.Run("named "+filename, func(t *testing.T) {
			media := &fakeMediaStorage{echoBase: coverTestPublicBaseURL}
			svc := serverMediaService(testsupport.NewStubRepo(), media, media, nil)

			got, err := svc.media.UploadImage(context.Background(), uploadImageInput(filename, fetchTestJPEG))

			require.NoError(t, err)
			assert.Regexp(t, `^pending/images/[0-9a-f]{32}\.jpg$`, got.Key)
			assert.Equal(t, []string{"image/jpeg"}, media.uploadTypes)
			assert.Equal(t, fetchTestJPEG, media.uploadBody)
		})
	}
}

func TestUploadImage_RejectedContentNamesTheFileField(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		data     []byte
	}{
		{name: "text", filename: "a.txt", data: []byte(strings.Repeat("a", 20))},
		{name: "text named as a photo", filename: "a.jpg", data: []byte(strings.Repeat("a", 20))},
		{name: "empty", filename: "a.jpg", data: []byte{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media := &fakeMediaStorage{echoBase: coverTestPublicBaseURL}
			svc := serverMediaService(testsupport.NewStubRepo(), media, media, nil)

			got, err := svc.media.UploadImage(context.Background(), uploadImageInput(tt.filename, tt.data))

			var invalid *errs.ValidationError
			require.ErrorAs(t, err, &invalid)
			assert.Equal(t, "file", invalid.Field)
			assert.Nil(t, got)
			assert.Empty(t, media.uploadKeys)
		})
	}
}

func TestUploadImage_WithoutStorage(t *testing.T) {
	svc := serverMediaService(testsupport.NewStubRepo(), nil, nil, nil)

	got, err := svc.media.UploadImage(context.Background(), uploadImageInput("a.jpg", fetchTestJPEG))

	require.ErrorIs(t, err, errs.ErrServiceUnavailable)
	assert.Nil(t, got)
}

// --- Photos added to the image archive ---

// --- AddArchiveImage: a photo added to the archive itself ---

var archiveTestWebP = []byte("converted-webp")

func archiveUploadService(repo NewsRepository, media *fakeMediaStorage, processor ImageProcessor) *NewsService {
	return newsServiceOver(repo, slog.New(&captureHandler{}), media, media, coverTestPublicBaseURL, nil,
		nil, nil, processor, WithServerMedia(serverTestBaseURL))
}

func TestAddArchiveImage_StoresTheConvertedPhoto(t *testing.T) {
	tests := []struct {
		name     string
		base     string
		filename string
		data     []byte
		onServer bool
	}{
		{name: "in the cloud", base: coverTestPublicBaseURL, filename: "Кіт.jpg", data: fetchTestJPEG},
		{name: "kept by the server", base: serverTestBaseURL, filename: "a.png", data: fetchTestPNG, onServer: true},
		{name: "wrong name and content type", base: coverTestPublicBaseURL, filename: "a.txt", data: fetchTestJPEG},
		{name: "gif without a name", base: coverTestPublicBaseURL, data: imageTestGIF},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			media := &fakeMediaStorage{echoBase: tt.base}
			processor := &fakeImageProcessor{output: []byte("cropped"), fitOutput: archiveTestWebP}
			file := uploadImageInput(tt.filename, tt.data)
			file.ContentType = "text/plain"

			got, err := archiveUploadService(repo, media, processor).media.AddArchiveImage(context.Background(),
				ArchiveUpload{File: file, Caption: "  Кіт на даху \n", Author: "\t Олена "})

			require.NoError(t, err)
			require.Len(t, media.uploadKeys, 1)
			assert.Regexp(t, `^archive/[0-9a-f]{32}\.webp$`, media.uploadKeys[0])
			assert.Equal(t, []string{"image/webp"}, media.uploadTypes)
			assert.Equal(t, archiveTestWebP, media.uploadBody)
			assert.Equal(t, [][]byte{tt.data}, processor.fitInputs)
			assert.Empty(t, processor.coverInputs, "the photo is kept whole, not cropped")
			assert.Equal(t, tt.onServer, got.OnServer)
			require.NotNil(t, got.Image)
			assert.Equal(t, tt.base+"/"+media.uploadKeys[0], got.Image.URL)
			assert.Equal(t, models.ArchiveKindUpload, got.Image.Kind)
			assert.Equal(t, "Кіт на даху", got.Image.Caption)
			assert.Equal(t, "Олена", got.Image.Author)
			assert.Empty(t, got.Image.NewsSlug)
			assert.Empty(t, got.Image.NewsTitle)
			assert.False(t, got.Image.NewsCreatedAt.IsZero())
			require.Len(t, repo.ArchiveUploads, 1)
			assert.Equal(t, *got.Image, *repo.ArchiveUploads[0])
			assert.Empty(t, media.deleteKeys)
		})
	}
}

func TestAddArchiveImage_AcceptsTheLongestCredits(t *testing.T) {
	caption, author := strings.Repeat("ї", MaxCaptionLen), strings.Repeat("є", MaxAuthorLen)
	media := &fakeMediaStorage{echoBase: coverTestPublicBaseURL}
	svc := archiveUploadService(testsupport.NewStubRepo(), media, &fakeImageProcessor{output: archiveTestWebP})

	got, err := svc.media.AddArchiveImage(context.Background(), ArchiveUpload{
		File: uploadImageInput("a.jpg", fetchTestJPEG), Caption: " " + caption + " ", Author: " " + author + " ",
	})

	require.NoError(t, err)
	assert.Equal(t, caption, got.Image.Caption)
	assert.Equal(t, author, got.Image.Author)
}

func TestAddArchiveImage_Failures(t *testing.T) {
	big := append(append([]byte{}, fetchTestJPEG...), make([]byte, MaxCoverBytes)...)
	photo := uploadImageInput("a.jpg", fetchTestJPEG)
	tests := []struct {
		name        string
		upload      ArchiveUpload
		processErr  error
		storeErr    error
		want        error
		validation  bool
		storageCall bool
	}{
		{name: "no body", upload: ArchiveUpload{File: CoverUpload{Filename: "a.jpg"}},
			want: errs.ErrInvalidInput, validation: true},
		{name: "empty body", upload: ArchiveUpload{File: uploadImageInput("a.jpg", nil)},
			want: errs.ErrInvalidInput, validation: true},
		{name: "unsupported type", upload: ArchiveUpload{File: uploadImageInput("a.jpg", []byte("just some text"))},
			want: errs.ErrInvalidInput, validation: true},
		{name: "too large", upload: ArchiveUpload{File: uploadImageInput("a.jpg", big)},
			want: errs.ErrPayloadTooLarge},
		{name: "long caption", upload: ArchiveUpload{File: photo, Caption: strings.Repeat("ї", MaxCaptionLen+1)},
			want: errs.ErrInvalidInput, validation: true},
		{name: "long author", upload: ArchiveUpload{File: photo, Author: strings.Repeat("є", MaxAuthorLen+1)},
			want: errs.ErrInvalidInput, validation: true},
		{name: "undecodable image", upload: ArchiveUpload{File: photo},
			processErr: imgconverter.ErrUnsupportedImage, want: errs.ErrInvalidInput, validation: true},
		{name: "storage failure", upload: ArchiveUpload{File: photo}, storeErr: errors.New("storage down"),
			want: errs.ErrServiceUnavailable, storageCall: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The table shares readers, so each case starts from the beginning.
			if body, ok := tt.upload.File.Body.(*bytes.Reader); ok {
				_, err := body.Seek(0, 0)
				require.NoError(t, err)
			}
			repo := testsupport.NewStubRepo()
			media := &fakeMediaStorage{echoBase: coverTestPublicBaseURL, uploadErr: tt.storeErr}
			processor := &fakeImageProcessor{output: archiveTestWebP, err: tt.processErr}

			got, err := archiveUploadService(repo, media, processor).media.AddArchiveImage(context.Background(), tt.upload)

			require.ErrorIs(t, err, tt.want)
			if tt.validation {
				var invalid *errs.ValidationError
				assert.ErrorAs(t, err, &invalid)
			}
			assert.Nil(t, got)
			assert.Empty(t, repo.ArchiveUploads)
			if !tt.storageCall {
				assert.Empty(t, media.uploadKeys)
			}
		})
	}
}

func TestAddArchiveImage_WithoutStorage(t *testing.T) {
	repo := testsupport.NewStubRepo()
	svc := serverMediaService(repo, nil, nil, nil)

	got, err := svc.media.AddArchiveImage(context.Background(),
		ArchiveUpload{File: uploadImageInput("a.jpg", fetchTestJPEG)})

	require.ErrorIs(t, err, errs.ErrServiceUnavailable)
	assert.Nil(t, got)
	assert.Empty(t, repo.ArchiveUploads)
}

// cancellingArchiveRepo fails to save the row because the request is gone.
type cancellingArchiveRepo struct {
	*testsupport.StubRepo
	cancel context.CancelFunc
}

func (r *cancellingArchiveRepo) AddArchiveImage(context.Context, *models.ArchiveImage) error {
	r.cancel()

	return context.Canceled
}

// liveDeleteMedia records whether each Delete was given a context that still works.
type liveDeleteMedia struct {
	*fakeMediaStorage
	deleteCtxErrs []error
}

func (m *liveDeleteMedia) Delete(ctx context.Context, key string) error {
	m.deleteCtxErrs = append(m.deleteCtxErrs, ctx.Err())

	return m.fakeMediaStorage.Delete(ctx, key)
}

func TestAddArchiveImage_UnsavedRowDeletesTheStoredFile(t *testing.T) {
	dbDown := errors.New("database is down")
	tests := []struct {
		name string
		// storedURL is what the storage answers when it keeps the file under another key.
		storedURL string
		wantKey   string
		cancelled bool
	}{
		{name: "database failure"},
		{name: "kept by the server under another key",
			storedURL: serverTestBaseURL + "/archive/kept-1a2b3c4d.webp", wantKey: "archive/kept-1a2b3c4d.webp"},
		{name: "request already cancelled", cancelled: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			stub := testsupport.NewStubRepo()
			stub.AddArchiveErr = dbDown
			var repo NewsRepository = stub
			want := dbDown
			if tt.cancelled {
				repo, want = &cancellingArchiveRepo{StubRepo: stub, cancel: cancel}, context.Canceled
			}
			media := &liveDeleteMedia{fakeMediaStorage: &fakeMediaStorage{uploadURL: tt.storedURL}}
			if tt.storedURL == "" {
				media.echoBase = coverTestPublicBaseURL
			}
			svc := newsServiceOver(repo, slog.New(&captureHandler{}), media, media, coverTestPublicBaseURL, nil,
				nil, nil, &fakeImageProcessor{output: archiveTestWebP}, WithServerMedia(serverTestBaseURL))

			got, err := svc.media.AddArchiveImage(ctx, ArchiveUpload{File: uploadImageInput("a.jpg", fetchTestJPEG)})

			require.ErrorIs(t, err, want)
			assert.Nil(t, got)
			require.Len(t, media.uploadKeys, 1)
			wantKey := tt.wantKey
			if wantKey == "" {
				wantKey = media.uploadKeys[0]
			}
			assert.Equal(t, []string{wantKey}, media.deleteKeys)
			assert.Equal(t, []error{nil}, media.deleteCtxErrs)
		})
	}
}

// --- An archive/ photo picked for an article ---

func TestArchivePhoto_IsCopiedAndNeverDeleted(t *testing.T) {
	for name, base := range map[string]string{"cloud": coverTestPublicBaseURL, "server": serverTestBaseURL} {
		t.Run(name, func(t *testing.T) {
			const key = "archive/0123456789abcdef0123456789abcdef.webp"
			archived := base + "/" + key
			repo := testsupport.NewStubRepo()
			storage := &fakeImageStorage{echoBase: coverTestPublicBaseURL}
			media := &fakeMediaStorage{downloadData: fetchTestJPEG, echoBase: coverTestPublicBaseURL}
			svc := serverMediaService(repo, storage, media, &fakeFetcher{err: errors.New("must not fetch")})
			input := validInput()
			input.CoverURL = archived
			input.Images = imageInputs(archived)

			created, err := svc.Create(context.Background(), input)

			require.NoError(t, err)
			assert.Equal(t, []string{key, key}, media.downloadKeys)
			require.Len(t, storage.uploadKeys, 1)
			require.Len(t, media.uploadKeys, 1)
			assert.True(t, strings.HasPrefix(storage.uploadKeys[0], "covers/"), storage.uploadKeys[0])
			assert.True(t, strings.HasPrefix(media.uploadKeys[0], "images/"), media.uploadKeys[0])
			assert.Equal(t, coverTestPublicBaseURL+"/"+storage.uploadKeys[0], created.Media.Cover.URL)
			assert.Equal(t, []string{coverTestPublicBaseURL + "/" + media.uploadKeys[0]}, testsupport.PhotoURLs(created.Media.Images))
			assert.Empty(t, storage.deleteKeys)
			assert.Empty(t, media.deleteKeys)

			require.NoError(t, svc.Delete(context.Background(), created.Slug))

			assert.Equal(t, storage.uploadKeys, storage.deleteKeys)
			assert.Equal(t, media.uploadKeys, media.deleteKeys)
		})
	}
}

// --- DeleteArchiveImage: an archive upload removed for good ---

const archiveDeleteKey = "archive/0123456789abcdef0123456789abcdef.webp"

// deleteWatchingMedia records, at each Delete, the archive rows left and the context state.
type deleteWatchingMedia struct {
	*fakeMediaStorage
	repo          *testsupport.StubRepo
	rowsAtDelete  []int
	deleteCtxErrs []error
}

func (m *deleteWatchingMedia) Delete(ctx context.Context, key string) error {
	m.rowsAtDelete = append(m.rowsAtDelete, len(m.repo.ArchiveUploads))
	m.deleteCtxErrs = append(m.deleteCtxErrs, ctx.Err())

	return m.fakeMediaStorage.Delete(ctx, key)
}

// cancellingDeleteRepo deletes the row and then loses the request.
type cancellingDeleteRepo struct {
	*testsupport.StubRepo
	cancel context.CancelFunc
}

func (r *cancellingDeleteRepo) DeleteArchiveImage(ctx context.Context, url string) error {
	defer r.cancel()

	return r.StubRepo.DeleteArchiveImage(ctx, url)
}

func seedArchiveUploads(repo *testsupport.StubRepo, urls ...string) {
	for _, url := range urls {
		repo.ArchiveUploads = append(repo.ArchiveUploads, &models.ArchiveImage{URL: url, Kind: models.ArchiveKindUpload})
	}
}

func TestDeleteArchiveImage_Success_DeletesTheRowThenTheFile(t *testing.T) {
	tests := []struct {
		name string
		base string
		pad  string
	}{
		{name: "in the cloud", base: coverTestPublicBaseURL},
		{name: "kept by the server", base: serverTestBaseURL},
		{name: "spaces around the url are trimmed", base: coverTestPublicBaseURL, pad: " \n\t"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := tt.base + "/" + archiveDeleteKey
			other := tt.base + "/archive/other.webp"
			repo := testsupport.NewStubRepo()
			seedArchiveUploads(repo, target, other)
			media := &deleteWatchingMedia{fakeMediaStorage: &fakeMediaStorage{}, repo: repo}
			svc := serverMediaService(repo, nil, media, nil)

			err := svc.media.DeleteArchiveImage(context.Background(), tt.pad+target+tt.pad)

			require.NoError(t, err)
			assert.Equal(t, []string{target}, repo.ArchiveDeleteURLs)
			require.Len(t, repo.ArchiveUploads, 1)
			assert.Equal(t, other, repo.ArchiveUploads[0].URL)
			assert.Equal(t, []string{archiveDeleteKey}, media.deleteKeys)
			assert.Equal(t, []int{1}, media.rowsAtDelete, "the row goes before the file")
		})
	}
}

func TestDeleteArchiveImage_UnownedURL_KeepsTheStoredFile(t *testing.T) {
	tests := []struct {
		name string
		url  string
	}{
		{name: "another host", url: "https://elsewhere.example/" + archiveDeleteKey},
		{name: "cover key", url: coverTestPublicBaseURL + "/covers/x-12345678.webp"},
		{name: "article photo key", url: coverTestPublicBaseURL + "/images/x-12345678.webp"},
		{name: "traversal out of the archive", url: coverTestPublicBaseURL + "/archive/../covers/x.webp"},
		{name: "escaped traversal", url: coverTestPublicBaseURL + "/archive/%2E%2E/covers/x.webp"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			seedArchiveUploads(repo, tt.url)
			media := &fakeMediaStorage{}
			svc := serverMediaService(repo, nil, media, nil)

			err := svc.media.DeleteArchiveImage(context.Background(), tt.url)

			require.NoError(t, err)
			assert.Empty(t, repo.ArchiveUploads)
			assert.Empty(t, media.deleteKeys)
		})
	}
}

func TestDeleteArchiveImage_RepoError_KeepsTheStoredFile(t *testing.T) {
	dbDown := errors.New("database is down")
	upload := coverTestPublicBaseURL + "/" + archiveDeleteKey
	cover := coverTestPublicBaseURL + "/covers/nova-22222222.webp"
	photo := coverTestPublicBaseURL + "/images/nova-33333333.webp"
	tests := []struct {
		name    string
		url     string
		repoErr error
		want    error
	}{
		{name: "no such upload", url: coverTestPublicBaseURL + "/archive/missing.webp", want: errs.ErrArchiveImageNotFound},
		{name: "article cover", url: cover, want: errs.ErrArchiveImageNotFound},
		{name: "article photo", url: photo, want: errs.ErrArchiveImageNotFound},
		{name: "database failure", url: upload, repoErr: dbDown, want: dbDown},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			news := seedArchiveArticle(repo, "nova", time.Now().UTC(), cover, ImageInput{URL: photo})
			seedArchiveUploads(repo, upload)
			repo.DeleteArchiveErr = tt.repoErr
			media := &fakeMediaStorage{}
			svc := serverMediaService(repo, nil, media, nil)

			err := svc.media.DeleteArchiveImage(context.Background(), tt.url)

			require.ErrorIs(t, err, tt.want)
			assert.Empty(t, media.deleteKeys)
			assert.Len(t, repo.ArchiveUploads, 1)
			assert.Equal(t, cover, news.Media.Cover.URL)
			assert.Equal(t, []string{photo}, testsupport.PhotoURLs(news.Media.Images))
		})
	}
}

func TestDeleteArchiveImage_EmptyURL_IsRejected(t *testing.T) {
	for name, url := range map[string]string{"empty": "", "only spaces": " \t\n "} {
		t.Run(name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			media := &fakeMediaStorage{}
			svc := serverMediaService(repo, nil, media, nil)

			err := svc.media.DeleteArchiveImage(context.Background(), url)

			var invalid *errs.ValidationError
			require.ErrorAs(t, err, &invalid)
			assert.Equal(t, "url", invalid.Field)
			assert.Empty(t, repo.ArchiveDeleteURLs)
			assert.Empty(t, media.deleteKeys)
		})
	}
}

func TestDeleteArchiveImage_StorageFailure_IsLoggedNotReturned(t *testing.T) {
	target := coverTestPublicBaseURL + "/" + archiveDeleteKey
	repo := testsupport.NewStubRepo()
	seedArchiveUploads(repo, target)
	media := &fakeMediaStorage{deleteErr: errors.New("storage down")}
	logs := &captureHandler{}
	svc := newsServiceOver(repo, slog.New(logs), nil, media, coverTestPublicBaseURL, nil, nil, nil, nil)

	err := svc.media.DeleteArchiveImage(context.Background(), target)

	require.NoError(t, err)
	assert.Empty(t, repo.ArchiveUploads)
	assert.Equal(t, []string{archiveDeleteKey}, media.deleteKeys)
	assert.True(t, logs.hasFC("mediaService_DeleteArchiveImage"), "the orphan file must be logged")
}

func TestDeleteArchiveImage_CancelledRequest_StillDeletesTheFile(t *testing.T) {
	target := coverTestPublicBaseURL + "/" + archiveDeleteKey
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stub := testsupport.NewStubRepo()
	seedArchiveUploads(stub, target)
	media := &deleteWatchingMedia{fakeMediaStorage: &fakeMediaStorage{}, repo: stub}
	svc := serverMediaService(&cancellingDeleteRepo{StubRepo: stub, cancel: cancel}, nil, media, nil)

	err := svc.media.DeleteArchiveImage(ctx, target)

	require.NoError(t, err)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	assert.Equal(t, []string{archiveDeleteKey}, media.deleteKeys)
	assert.Equal(t, []error{nil}, media.deleteCtxErrs)
}

func TestDeleteArchiveImage_WithoutStorage_DeletesTheRow(t *testing.T) {
	target := coverTestPublicBaseURL + "/" + archiveDeleteKey
	repo := testsupport.NewStubRepo()
	seedArchiveUploads(repo, target)
	svc := serverMediaService(repo, nil, nil, nil)

	err := svc.media.DeleteArchiveImage(context.Background(), target)

	require.NoError(t, err)
	assert.Empty(t, repo.ArchiveUploads)
}

// --- AddArchiveImage by link ---

const externalPhotoLink = "https://elsewhere.example/photos/cat.jpg"

// archiveLinkService is archiveUploadService with a fetcher for pasted links.
func archiveLinkService(
	repo NewsRepository,
	media *fakeMediaStorage,
	fetcher ImageFetcher,
	processor ImageProcessor,
) *NewsService {
	return newsServiceOver(repo, slog.New(&captureHandler{}), media, media, coverTestPublicBaseURL, fetcher,
		nil, nil, processor, WithServerMedia(serverTestBaseURL))
}

func TestAddArchiveImage_ExternalLink_StoresTheFetchedPhoto(t *testing.T) {
	tests := []struct {
		name string
		link string
		pad  string
	}{
		{name: "https", link: externalPhotoLink},
		{name: "http", link: "http://elsewhere.example/cat.jpg"},
		{name: "spaces around the link are trimmed", link: externalPhotoLink, pad: " \n\t"},
		{name: "another host with a storage-like path", link: "https://elsewhere.example/covers/cat.jpg"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			media := &fakeMediaStorage{echoBase: coverTestPublicBaseURL}
			fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
			processor := &fakeImageProcessor{output: []byte("cropped"), fitOutput: archiveTestWebP}

			got, err := archiveLinkService(repo, media, fetcher, processor).media.AddArchiveImage(context.Background(),
				ArchiveUpload{
					Link:    tt.pad + tt.link + tt.pad,
					File:    uploadImageInput("ignored.png", fetchTestPNG),
					Caption: "  Кіт на даху \n",
					Author:  "\t Олена ",
				})

			require.NoError(t, err)
			assert.Equal(t, []string{tt.link}, fetcher.calls)
			assert.Empty(t, media.downloadKeys)
			assert.Equal(t, [][]byte{fetchTestJPEG}, processor.fitInputs, "the linked photo, not the file")
			assert.Empty(t, processor.coverInputs, "the photo is kept whole, not cropped")
			require.Len(t, media.uploadKeys, 1)
			assert.Regexp(t, `^archive/[0-9a-f]{32}\.webp$`, media.uploadKeys[0])
			assert.Equal(t, archiveTestWebP, media.uploadBody)
			require.NotNil(t, got.Image)
			assert.Equal(t, coverTestPublicBaseURL+"/"+media.uploadKeys[0], got.Image.URL)
			assert.Equal(t, models.ArchiveKindUpload, got.Image.Kind)
			assert.Equal(t, "Кіт на даху", got.Image.Caption)
			assert.Equal(t, "Олена", got.Image.Author)
			require.Len(t, repo.ArchiveUploads, 1)
			assert.Equal(t, *got.Image, *repo.ArchiveUploads[0])
			assert.Empty(t, media.deleteKeys)
		})
	}
}

func TestAddArchiveImage_StorageLink_ReadsTheStorage(t *testing.T) {
	tests := []struct {
		name string
		link string
		key  string
	}{
		{name: "article cover", link: coverTestPublicBaseURL + "/covers/x-12345678.webp", key: "covers/x-12345678.webp"},
		{name: "article photo", link: coverTestPublicBaseURL + "/images/x-12345678.webp", key: "images/x-12345678.webp"},
		{name: "archive upload", link: coverTestPublicBaseURL + "/archive/x.webp", key: "archive/x.webp"},
		{name: "kept by the server", link: serverTestBaseURL + "/archive/x.webp", key: "archive/x.webp"},
		{name: "escaped name", link: coverTestPublicBaseURL + "/covers/%D0%9A%D1%96%D1%82.webp", key: "covers/Кіт.webp"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			media := &fakeMediaStorage{downloadData: fetchTestJPEG, echoBase: coverTestPublicBaseURL}
			fetcher := &fakeFetcher{err: errors.New("must not fetch")}
			processor := &fakeImageProcessor{fitOutput: archiveTestWebP}

			got, err := archiveLinkService(repo, media, fetcher, processor).media.AddArchiveImage(context.Background(),
				ArchiveUpload{Link: tt.link})

			require.NoError(t, err)
			assert.Equal(t, []string{tt.key}, media.downloadKeys)
			assert.Empty(t, fetcher.calls)
			assert.Equal(t, [][]byte{fetchTestJPEG}, processor.fitInputs)
			require.Len(t, media.uploadKeys, 1)
			assert.Regexp(t, `^archive/[0-9a-f]{32}\.webp$`, media.uploadKeys[0])
			assert.Equal(t, coverTestPublicBaseURL+"/"+media.uploadKeys[0], got.Image.URL)
			assert.Len(t, repo.ArchiveUploads, 1)
			assert.Empty(t, media.deleteKeys, "the source stays")
		})
	}
}

func TestAddArchiveImage_BlankLink_TakesTheFile(t *testing.T) {
	repo := testsupport.NewStubRepo()
	media := &fakeMediaStorage{echoBase: coverTestPublicBaseURL}
	fetcher := &fakeFetcher{err: errors.New("must not fetch")}
	processor := &fakeImageProcessor{fitOutput: archiveTestWebP}

	_, err := archiveLinkService(repo, media, fetcher, processor).media.AddArchiveImage(context.Background(),
		ArchiveUpload{Link: " \t\n ", File: uploadImageInput("a.jpg", fetchTestJPEG)})

	require.NoError(t, err)
	assert.Empty(t, fetcher.calls)
	assert.Equal(t, [][]byte{fetchTestJPEG}, processor.fitInputs)
	assert.Len(t, repo.ArchiveUploads, 1)
}

func TestAddArchiveImage_NotAWebLink_IsRejected(t *testing.T) {
	links := map[string]string{
		"ftp":            "ftp://elsewhere.example/cat.jpg",
		"javascript":     "javascript:alert(1)",
		"data":           "data:image/png;base64,iVBORw0KGgo=",
		"file":           "file:///etc/passwd",
		"without scheme": "elsewhere.example/cat.jpg",
		"relative":       "/covers/cat.jpg",
		"without host":   "https://",
	}

	for name, link := range links {
		t.Run(name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			media := &fakeMediaStorage{echoBase: coverTestPublicBaseURL}
			fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
			svc := archiveLinkService(repo, media, fetcher, &fakeImageProcessor{fitOutput: archiveTestWebP})

			got, err := svc.media.AddArchiveImage(context.Background(),
				ArchiveUpload{Link: link, File: uploadImageInput("a.jpg", fetchTestJPEG)})

			var invalid *errs.ValidationError
			require.ErrorAs(t, err, &invalid)
			assert.Equal(t, "url", invalid.Field)
			assert.Nil(t, got)
			assert.Empty(t, fetcher.calls)
			assert.Empty(t, media.downloadKeys)
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, repo.ArchiveUploads)
		})
	}
}

func TestAddArchiveImage_LinkFailures_StoreNothing(t *testing.T) {
	unreachable := errors.New("host unreachable")
	own := coverTestPublicBaseURL + "/covers/x.webp"
	big := append(append([]byte{}, fetchTestJPEG...), make([]byte, MaxCoverBytes)...)
	tests := []struct {
		name    string
		upload  ArchiveUpload
		fetcher fakeFetcher
		media   fakeMediaStorage
		process error
		// want is matched with errors.Is; field is the field of the expected ValidationError.
		want  error
		field string
	}{
		{name: "fetch failure", upload: ArchiveUpload{Link: externalPhotoLink},
			fetcher: fakeFetcher{err: unreachable}, want: unreachable},
		{name: "not an image", upload: ArchiveUpload{Link: externalPhotoLink},
			fetcher: fakeFetcher{data: []byte("<html>"), mime: "text/html"}, field: "url"},
		{name: "too large", upload: ArchiveUpload{Link: externalPhotoLink},
			fetcher: fakeFetcher{data: big, mime: "image/jpeg"}, field: "url"},
		{name: "undecodable image", upload: ArchiveUpload{Link: externalPhotoLink},
			fetcher: fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"},
			process: imgconverter.ErrUnsupportedImage, field: "url"},
		{name: "stored object is gone", upload: ArchiveUpload{Link: own},
			media: fakeMediaStorage{downloadErr: errs.ErrObjectNotFound}, field: "url"},
		{name: "stored object is too large", upload: ArchiveUpload{Link: own},
			media: fakeMediaStorage{downloadErr: errs.ErrPayloadTooLarge}, field: "url"},
		{name: "stored object is not an image", upload: ArchiveUpload{Link: own},
			media: fakeMediaStorage{downloadData: []byte("just some text")}, field: "url"},
		{name: "long caption",
			upload:  ArchiveUpload{Link: externalPhotoLink, Caption: strings.Repeat("ї", MaxCaptionLen+1)},
			fetcher: fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}, field: "caption"},
		{name: "long author",
			upload:  ArchiveUpload{Link: externalPhotoLink, Author: strings.Repeat("є", MaxAuthorLen+1)},
			fetcher: fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}, field: "author"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := testsupport.NewStubRepo()
			media, fetcher := tt.media, tt.fetcher
			media.echoBase = coverTestPublicBaseURL
			processor := &fakeImageProcessor{fitOutput: archiveTestWebP, err: tt.process}
			svc := archiveLinkService(repo, &media, &fetcher, processor)

			got, err := svc.media.AddArchiveImage(context.Background(), tt.upload)

			require.Error(t, err)
			if tt.want != nil {
				assert.ErrorIs(t, err, tt.want)
			}
			if tt.field != "" {
				var invalid *errs.ValidationError
				require.ErrorAs(t, err, &invalid)
				assert.Equal(t, tt.field, invalid.Field)
			}
			if tt.field == "caption" || tt.field == "author" {
				assert.Empty(t, fetcher.calls, "credits are checked before the link is fetched")
			}
			assert.Nil(t, got)
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, repo.ArchiveUploads)
		})
	}
}

func TestAddArchiveImage_LinkWithoutStorageOrFetcher_IsUnavailable(t *testing.T) {
	fetcher := &fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}
	media := &fakeMediaStorage{echoBase: coverTestPublicBaseURL}
	repo := testsupport.NewStubRepo()
	services := map[string]*NewsService{
		"no storage": serverMediaService(repo, nil, nil, fetcher),
		"no fetcher": archiveUploadService(repo, media, &fakeImageProcessor{fitOutput: archiveTestWebP}),
	}

	for name, svc := range services {
		t.Run(name, func(t *testing.T) {
			got, err := svc.media.AddArchiveImage(context.Background(), ArchiveUpload{Link: externalPhotoLink})

			require.ErrorIs(t, err, errs.ErrServiceUnavailable)
			assert.Nil(t, got)
			assert.Empty(t, media.uploadKeys)
			assert.Empty(t, repo.ArchiveUploads)
		})
	}
}

func TestAddArchiveImage_LinkUnsavedRow_DeletesOnlyTheNewFile(t *testing.T) {
	dbDown := errors.New("database is down")
	repo := testsupport.NewStubRepo()
	repo.AddArchiveErr = dbDown
	media := &fakeMediaStorage{downloadData: fetchTestJPEG, echoBase: coverTestPublicBaseURL}
	svc := archiveLinkService(repo, media, &fakeFetcher{}, &fakeImageProcessor{fitOutput: archiveTestWebP})

	got, err := svc.media.AddArchiveImage(context.Background(),
		ArchiveUpload{Link: coverTestPublicBaseURL + "/covers/x.webp"})

	require.ErrorIs(t, err, dbDown)
	assert.Nil(t, got)
	require.Len(t, media.uploadKeys, 1)
	assert.Equal(t, media.uploadKeys, media.deleteKeys)
}

// --- AddArchiveImage: what is logged when the photo cannot be read or converted ---

// errorRecordFCs returns the fc attribute of every error-level record.
func errorRecordFCs(logs *captureHandler) []string {
	var fcs []string
	for _, record := range logs.records {
		if record.Level != slog.LevelError {
			continue
		}
		fc := ""
		record.Attrs(func(attr slog.Attr) bool {
			if attr.Key == "fc" {
				fc = attr.Value.String()
			}

			return true
		})
		fcs = append(fcs, fc)
	}

	return fcs
}

// addArchiveLogged runs AddArchiveImage over the given doubles and returns what was logged.
func addArchiveLogged(
	t *testing.T,
	upload ArchiveUpload,
	media *fakeMediaStorage,
	fetcher *fakeFetcher,
	processErr error,
) (*captureHandler, error) {
	t.Helper()
	logs, repo := &captureHandler{}, testsupport.NewStubRepo()
	media.echoBase = coverTestPublicBaseURL
	processor := &fakeImageProcessor{fitOutput: archiveTestWebP, err: processErr}
	svc := newsServiceOver(repo, slog.New(logs), media, media, coverTestPublicBaseURL, fetcher, nil, nil, processor)

	got, err := svc.media.AddArchiveImage(context.Background(), upload)

	require.Error(t, err)
	assert.Nil(t, got)
	assert.Empty(t, media.uploadKeys)
	assert.Empty(t, repo.ArchiveUploads)

	return logs, err
}

func TestAddArchiveImage_ServerFailure_IsLogged(t *testing.T) {
	own := coverTestPublicBaseURL + "/covers/x.webp"
	refused := errors.New("connection refused")
	broken := errors.New("converter is broken")
	tests := []struct {
		name    string
		upload  ArchiveUpload
		fetcher fakeFetcher
		media   fakeMediaStorage
		process error
		want    error
	}{
		{name: "fetcher unavailable", upload: ArchiveUpload{Link: externalPhotoLink},
			fetcher: fakeFetcher{err: fmt.Errorf("fetch: %w", errs.ErrServiceUnavailable)},
			want:    errs.ErrServiceUnavailable},
		{name: "unclassified fetch failure", upload: ArchiveUpload{Link: externalPhotoLink},
			fetcher: fakeFetcher{err: refused}, want: refused},
		{name: "own link cannot be downloaded", upload: ArchiveUpload{Link: own},
			media: fakeMediaStorage{downloadErr: refused}, want: errs.ErrServiceUnavailable},
		{name: "converter unavailable for a link", upload: ArchiveUpload{Link: externalPhotoLink},
			fetcher: fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"}, process: broken,
			want: errs.ErrServiceUnavailable},
		{name: "converter unavailable for a file",
			upload:  ArchiveUpload{File: uploadImageInput("a.jpg", fetchTestJPEG)},
			process: broken, want: errs.ErrServiceUnavailable},
		{name: "file cannot be read", upload: ArchiveUpload{File: CoverUpload{Body: iotest.ErrReader(refused)}},
			want: refused},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media, fetcher := tt.media, tt.fetcher

			logs, err := addArchiveLogged(t, tt.upload, &media, &fetcher, tt.process)

			require.ErrorIs(t, err, tt.want)
			assert.Equal(t, []string{"mediaService_AddArchiveImage"}, errorRecordFCs(logs))
		})
	}
}

func TestAddArchiveImage_ClientMistake_IsNotLogged(t *testing.T) {
	own := coverTestPublicBaseURL + "/covers/x.webp"
	big := append(append([]byte{}, fetchTestJPEG...), make([]byte, MaxCoverBytes)...)
	tests := []struct {
		name    string
		upload  ArchiveUpload
		fetcher fakeFetcher
		media   fakeMediaStorage
		process error
		want    error
	}{
		{name: "bad scheme", upload: ArchiveUpload{Link: "ftp://elsewhere.example/cat.jpg"},
			want: errs.ErrInvalidInput},
		{name: "link to no image", upload: ArchiveUpload{Link: externalPhotoLink},
			fetcher: fakeFetcher{data: []byte("<html>"), mime: "text/html"}, want: errs.ErrInvalidInput},
		{name: "linked image too large", upload: ArchiveUpload{Link: externalPhotoLink},
			fetcher: fakeFetcher{data: big, mime: "image/jpeg"}, want: errs.ErrPayloadTooLarge},
		{name: "fetcher stops at the size limit", upload: ArchiveUpload{Link: externalPhotoLink},
			fetcher: fakeFetcher{err: errs.ErrPayloadTooLarge}, want: errs.ErrPayloadTooLarge},
		{name: "fetcher refuses the link", upload: ArchiveUpload{Link: externalPhotoLink},
			fetcher: fakeFetcher{err: errs.ErrInvalidInput}, want: errs.ErrInvalidInput},
		{name: "own link is gone", upload: ArchiveUpload{Link: own},
			media: fakeMediaStorage{downloadErr: errs.ErrObjectNotFound}, want: errs.ErrInvalidInput},
		{name: "undecodable image", upload: ArchiveUpload{Link: externalPhotoLink},
			fetcher: fakeFetcher{data: fetchTestJPEG, mime: "image/jpeg"},
			process: imgconverter.ErrUnsupportedImage, want: errs.ErrInvalidInput},
		{name: "file is no image", upload: ArchiveUpload{File: uploadImageInput("a.jpg", []byte("text"))},
			want: errs.ErrInvalidInput},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			media, fetcher := tt.media, tt.fetcher

			logs, err := addArchiveLogged(t, tt.upload, &media, &fetcher, tt.process)

			require.ErrorIs(t, err, tt.want)
			assert.Empty(t, logs.records)
		})
	}
}
