package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// serverTestBaseURL is the address of photos kept by the site's own server.
const serverTestBaseURL = "https://mandat.example/media"

func serverMediaService(repo NewsRepository, storage ImageStorage, media MediaStorage, fetcher ImageFetcher) *NewsService {
	return NewNewsService(repo, slog.New(&captureHandler{}), storage, media, coverTestPublicBaseURL, fetcher,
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
	seeded.CoverURL = cover
	storage, media := &fakeImageStorage{}, &fakeMediaStorage{}
	svc := serverMediaService(repo, storage, media, &fakeFetcher{err: errors.New("must not fetch")})
	input := validInput()
	input.CoverURL = cover
	input.Images = imageInputs(photo)

	updated, err := svc.Update(context.Background(), slug, input)

	require.NoError(t, err)
	assert.Equal(t, cover, updated.CoverURL)
	assert.Equal(t, []string{photo}, updated.ImageURLs)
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
	seeded.CoverURL = cover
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
	assert.Equal(t, []string{coverTestPublicBaseURL + "/images/Новий кадр.jpg"}, updated.ImageURLs)
}

func TestServerMedia_ReplacedCoverAndDroppedPhotoAreDeleted(t *testing.T) {
	const slug = "vlasna"
	repo := testsupport.NewStubRepo()
	seeded := seedImageArticle(repo, slug, []string{serverTestBaseURL + "/images/vlasna-22222222.jpg"})
	seeded.CoverURL = serverTestBaseURL + "/covers/vlasna-11111111.jpg"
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
	assert.Equal(t, coverTestPublicBaseURL+"/"+storage.uploadKeys[0], created.CoverURL)
	assert.Equal(t, []string{coverTestPublicBaseURL + "/" + media.uploadKeys[0]}, created.ImageURLs)
	assert.Empty(t, media.deleteKeys)
}

func TestServerMedia_DeleteRemovesOwnPhotos(t *testing.T) {
	repo := testsupport.NewStubRepo()
	seeded := seedImageArticle(repo, "vlasna", []string{serverTestBaseURL + "/images/vlasna-22222222.jpg"})
	seeded.CoverURL = serverTestBaseURL + "/covers/vlasna-11111111.jpg"
	storage, media := &fakeImageStorage{}, &fakeMediaStorage{}

	require.NoError(t, serverMediaService(repo, storage, media, nil).Delete(context.Background(), seeded.Slug))

	assert.Equal(t, []string{"covers/vlasna-11111111.jpg"}, storage.deleteKeys)
	assert.Equal(t, []string{"images/vlasna-22222222.jpg"}, media.deleteKeys)
}

func TestServerMedia_AnotherHostsMediaIsNotOurs(t *testing.T) {
	repo := testsupport.NewStubRepo()
	seeded := seedImageArticle(repo, "vlasna", []string{"https://other.example/media/images/vlasna-22222222.jpg"})
	seeded.CoverURL = "https://other.example/media/covers/vlasna-11111111.jpg"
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
		opts []NewsOption
		want []string
	}{
		{name: "with server media", opts: []NewsOption{WithServerMedia(serverTestBaseURL)},
			want: []string{cloud, serverTestBaseURL + "/"}},
		{name: "without it", want: []string{cloud}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &prefixRecordingRepo{StubRepo: testsupport.NewStubRepo()}
			svc := NewNewsService(repo, slog.New(&captureHandler{}), &fakeImageStorage{}, &fakeMediaStorage{},
				coverTestPublicBaseURL, nil, nil, nil, nil, tt.opts...)

			_, err := svc.ListArchiveImages(context.Background(), 1, 10, "")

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

			got, err := svc.UploadImage(context.Background(), uploadImageInput("Кіт.JPG", fetchTestJPEG))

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

			got, err := svc.UploadImage(context.Background(), uploadImageInput(tt.filename, tt.data))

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

			got, err := svc.UploadImage(context.Background(), uploadImageInput(filename, fetchTestJPEG))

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

			got, err := svc.UploadImage(context.Background(), uploadImageInput(tt.filename, tt.data))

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

	got, err := svc.UploadImage(context.Background(), uploadImageInput("a.jpg", fetchTestJPEG))

	require.ErrorIs(t, err, errs.ErrServiceUnavailable)
	assert.Nil(t, got)
}
