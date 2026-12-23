package service

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/image/imgconverter"
	"github.com/maxaixs/mandat/backend/internal/models"
	"github.com/maxaixs/mandat/backend/internal/testsupport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- AddArchiveImage: a photo added to the archive itself ---

var archiveTestWebP = []byte("converted-webp")

func archiveUploadService(repo NewsRepository, media *fakeMediaStorage, processor ImageProcessor) *NewsService {
	return NewNewsService(repo, slog.New(&captureHandler{}), media, media, coverTestPublicBaseURL, nil,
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

			got, err := archiveUploadService(repo, media, processor).AddArchiveImage(context.Background(),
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

	got, err := svc.AddArchiveImage(context.Background(), ArchiveUpload{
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

			got, err := archiveUploadService(repo, media, processor).AddArchiveImage(context.Background(), tt.upload)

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

	got, err := svc.AddArchiveImage(context.Background(),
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
			svc := NewNewsService(repo, slog.New(&captureHandler{}), media, media, coverTestPublicBaseURL, nil,
				nil, nil, &fakeImageProcessor{output: archiveTestWebP}, WithServerMedia(serverTestBaseURL))

			got, err := svc.AddArchiveImage(ctx, ArchiveUpload{File: uploadImageInput("a.jpg", fetchTestJPEG)})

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
			assert.Equal(t, coverTestPublicBaseURL+"/"+storage.uploadKeys[0], created.CoverURL)
			assert.Equal(t, []string{coverTestPublicBaseURL + "/" + media.uploadKeys[0]}, created.ImageURLs)
			assert.Empty(t, storage.deleteKeys)
			assert.Empty(t, media.deleteKeys)

			require.NoError(t, svc.Delete(context.Background(), created.Slug))

			assert.Equal(t, storage.uploadKeys, storage.deleteKeys)
			assert.Equal(t, media.uploadKeys, media.deleteKeys)
		})
	}
}
