package service

// Photos and videos: uploads, conversion, the image archive and the media of articles.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/image/imgconverter"
	"github.com/maxaixs/mandat/backend/internal/models"
)

// Direct uploads wait under pending/<kind>/<32 hex>.<ext> until an article claims
// them; the article then owns <kind>/<slug>-<8 hex>.<ext>.
const (
	pendingIDBytes      = 16
	articleKeySuffixLen = 4
	// uploadSniffLen is how many leading bytes are read to check a pending upload.
	uploadSniffLen = 512
)

// pendingKeyPrefix holds direct uploads until an article claims them; an R2
// lifecycle rule deletes whatever is left there after a day.
const pendingKeyPrefix = "pending/"

// Image archive limits: photos per page by default and the search query length.
const (
	DefaultArchiveLimit = 24
	MaxArchiveQueryLen  = 100
)

// archiveKeyPrefix holds the photos added to the archive itself; no article owns them.
const archiveKeyPrefix = "archive/"

// archiveSaveTimeout bounds saving a stored photo, which outlives a cancelled request.
const archiveSaveTimeout = 10 * time.Second

// MaxCoverBytes caps one cover image, uploaded or fetched from a pasted URL.
const MaxCoverBytes = 10 << 20

// MaxImages caps the extra images of one article.
const MaxImages = 10

// coverKeyPrefix holds article covers: covers/<slug>-<8 hex>.<ext>, or the name the editor chose.
const coverKeyPrefix = "covers/"

// Stored file names the editor types: at most MaxFileNameLen characters; a taken name is
// numbered <name>-2 … <name>-MaxFileNameAttempts.
const (
	MaxFileNameLen      = 100
	MaxFileNameAttempts = 100
)

// Video limits.
const (
	// MaxVideoBytes caps one uploaded article video.
	MaxVideoBytes = 500 << 20
	// VideoUploadTTL is how long a presigned direct-upload URL stays valid
	// (images use the same window).
	VideoUploadTTL = 15 * time.Minute
)

// Supported video formats.
const (
	mimeMP4  = "video/mp4"
	mimeWebM = "video/webm"
)

// Canonical embed player roots.
const (
	youTubeEmbedBase = "https://www.youtube-nocookie.com/embed/"
	vimeoEmbedBase   = "https://player.vimeo.com/video/"
)

// imageUploads: browsers upload to pending/images/<32 hex>.<ext>; a saved article
// owns images/<slug>-<8 hex>.<ext>. Images follow the cover size cap.
var imageUploads = uploadKind{
	noun:          "image",
	field:         "images",
	typesHint:     "jpg, png, webp or gif",
	pendingPrefix: pendingKeyPrefix + "images/",
	articlePrefix: "images/",
	pendingKey:    regexp.MustCompile(`^pending/images/[0-9a-f]{32}\.(jpg|png|webp|gif)$`),
	maxBytes:      MaxCoverBytes,
	extByMIME:     imageExtByMIME,
	mimeByExt:     imageMIMEByExt,
	sniff:         http.DetectContentType,
}

// ebmlMagic opens every Matroska/WebM file.
var ebmlMagic = []byte{0x1A, 0x45, 0xDF, 0xA3}

var (
	youTubeIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
	vimeoIDPattern   = regexp.MustCompile(`^[0-9]{1,12}$`)
)

// videoUploads: browsers upload to pending/videos/<32 hex>.<ext>; a saved article
// owns videos/<slug>-<8 hex>.<ext>.
var videoUploads = uploadKind{
	noun:          "video",
	field:         "video_key",
	typesHint:     "mp4 or webm",
	pendingPrefix: pendingKeyPrefix + "videos/",
	articlePrefix: "videos/",
	pendingKey:    regexp.MustCompile(`^pending/videos/[0-9a-f]{32}\.(mp4|webm)$`),
	maxBytes:      MaxVideoBytes,
	extByMIME:     map[string]string{mimeMP4: "mp4", mimeWebM: "webm"},
	mimeByExt:     map[string]string{"mp4": mimeMP4, "webm": mimeWebM},
	sniff:         sniffVideo,
}

// imageExtByMIME maps supported MIME types onto the canonical key extension.
var imageExtByMIME = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/webp": "webp",
	"image/gif":  "gif",
}

// imageMIMEByExt maps accepted filename extensions onto their MIME types.
var imageMIMEByExt = map[string]string{
	"jpg":  "image/jpeg",
	"jpeg": "image/jpeg",
	"png":  "image/png",
	"webp": "image/webp",
	"gif":  "image/gif",
}

// ArchiveRepository lists the photos kept in the storage and saves and deletes the archive uploads.
// The service owns this contract; internal/repository/postgres implements it.
type ArchiveRepository interface {
	// ListArchiveImages lists stored covers, photos and archive uploads whose URL starts with one of
	// urlPrefixes and whose article title, caption or author contains query: newest first.
	ListArchiveImages(
		ctx context.Context,
		urlPrefixes []string,
		query string,
		limit int,
		offset int,
	) ([]*models.ArchiveImage, error)
	// AddArchiveImage saves a photo added to the archive itself and fills its NewsCreatedAt.
	AddArchiveImage(ctx context.Context, image *models.ArchiveImage) error
	// DeleteArchiveImage removes the archive upload stored at url.
	DeleteArchiveImage(ctx context.Context, url string) error
}

// MediaStorage presigns direct uploads and keeps the files of articles and of the image archive.
// The service owns this contract; internal/storage/r2 and internal/storage/fallback implement it.
type MediaStorage interface {
	PresignPut(ctx context.Context, key string, contentType string, size int64, ttl time.Duration) (string, error)
	Upload(ctx context.Context, key string, body io.Reader, contentType string) (string, error)
	Inspect(ctx context.Context, key string, n int) (int64, []byte, error)
	Copy(ctx context.Context, srcKey string, dstKey string) (string, error)
	Download(ctx context.Context, key string, maxBytes int64) ([]byte, error)
	Delete(ctx context.Context, key string) error
}

// ImageFetcher downloads pasted image URLs for cover storage.
// The service owns this contract; internal/image/imgdownloader implements it.
type ImageFetcher interface {
	Fetch(ctx context.Context, url string) ([]byte, string, error)
}

// ImageProcessor turns an accepted photo into the stored WebP: ToWebP crops a cover to
// 1280×800, FitToWebP keeps an article photo whole.
// The service owns this contract; internal/image/imgconverter implements it.
type ImageProcessor interface {
	ToWebP(data []byte) ([]byte, error)
	FitToWebP(data []byte) ([]byte, error)
}

// UploadRequest describes a file the editor is about to upload directly to storage.
type UploadRequest struct {
	ContentType string
	Size        int64
}

// PresignedUpload is a direct upload: PUT the file to UploadURL, then send Key
// with the article.
type PresignedUpload struct {
	Key       string
	UploadURL string
	ExpiresAt time.Time
}

// PendingImage is a photo uploaded through the server: send Key with the article. OnServer
// tells that the cloud storage is unavailable and the server keeps the photo for now.
type PendingImage struct {
	Key      string
	OnServer bool
}

// CoverUpload is a raw cover file supplied with a create or update call.
type CoverUpload struct {
	Body        io.Reader
	Filename    string
	ContentType string
	Size        int64
}

// ImageInput is one requested article image with its optional caption and author.
type ImageInput struct {
	URL     string
	Caption string
	Author  string
	// FileName names the stored file; empty keeps the automatic name. A new name on a
	// stored photo moves it.
	FileName string
}

// MediaInput is the requested media of an article save; its texts are already validated.
type MediaInput struct {
	// Cover, when non-nil, uploads a new cover image and replaces CoverURL.
	Cover         *CoverUpload
	CoverURL      string
	CoverCaption  string
	CoverAuthor   string
	CoverFileName string
	// VideoKey names a finished direct upload; it wins over VideoURL.
	VideoKey     string
	VideoURL     string
	VideoCaption string
	// Images nil keeps the current images with their captions and authors.
	Images []ImageInput
}

// ArchiveUpload is a photo to add to the image archive with its optional credits.
type ArchiveUpload struct {
	File CoverUpload
	// Link is the address of the photo; a non-empty one is used instead of File.
	Link    string
	Caption string
	Author  string
}

// AddedArchiveImage is a photo added to the archive. OnServer tells that the cloud storage is
// unavailable and the server keeps the photo for now.
type AddedArchiveImage struct {
	Image    *models.ArchiveImage
	OnServer bool
}

// ArchiveImagesResult is a page of the image archive.
type ArchiveImagesResult struct {
	Items   []*models.ArchiveImage
	Page    int
	Limit   int
	HasMore bool
}

// uploadKind describes one kind of direct upload: where it waits, where the
// article keeps it, and what its bytes must look like.
type uploadKind struct {
	noun          string // used in client messages: "video", "image"
	field         string // request field named in validation errors
	typesHint     string // accepted formats for client messages
	pendingPrefix string
	articlePrefix string
	pendingKey    *regexp.Regexp // group 1 is the extension
	maxBytes      int64
	extByMIME     map[string]string
	mimeByExt     map[string]string
	sniff         func([]byte) string
}

// coverImage is a cover whose bytes were read and checked before any write.
type coverImage struct {
	data        []byte
	ext         string
	contentType string
	// name is the file name the editor chose; empty means an automatic one.
	name string
}

// imageItem is one validated entry of the requested image list. Exactly one
// source is set: a kept URL, a checked pending upload, or a downloaded link.
// A converted pending upload carries both its key (deleted after the save) and image.
type imageItem struct {
	keepURL    string
	pendingKey string
	ext        string
	link       string
	// archiveKey names a stored photo copied for this article: another article's, or the
	// article's own one moved to a new name.
	archiveKey string
	// name is the file name the editor chose; empty means an automatic one.
	name string
	// caption and author follow the photo whatever its source.
	caption string
	author  string
	image   *coverImage
}

// videoChange is the validated video outcome of a create or update call.
// A non-empty pendingKey means an upload still has to be copied into place.
type videoChange struct {
	video      *models.Video
	pendingKey string
	ext        string
	// caption belongs to the pending upload; a known video carries its own.
	caption string
}

// mediaPlan is the validated media of a create or update call, ready to store.
type mediaPlan struct {
	// media is what is known before storing: the kept cover and a kept or embedded video.
	media  models.Media
	cover  *coverImage
	video  videoChange
	images []imageItem
}

// storedMedia lists the objects a call stored, so a failed save can remove them.
type storedMedia struct {
	coverKey  string
	videoKey  string
	imageKeys []string
}

// MediaService implements the business rules for photos and videos: uploads, the image archive
// and the media of articles, which NewsService saves with them.
type MediaService struct {
	repo   ArchiveRepository
	logger *slog.Logger
	// storage is nil when uploads are disabled.
	storage MediaStorage
	// mediaBases are the addresses of our stored files: the cloud's and, optionally, the server's.
	mediaBases []string
	// serverBase is the address of the files kept by the server; empty without them.
	serverBase string
	fetcher    ImageFetcher
	processor  ImageProcessor
}

// MediaOption customizes a MediaService.
type MediaOption func(*MediaService)

// WithServerMedia makes files under baseURL, kept by the server while the cloud storage is
// unavailable, stored files like those under publicBaseURL.
func WithServerMedia(baseURL string) MediaOption {
	return func(s *MediaService) {
		s.serverBase = baseURL
		s.mediaBases = append(s.mediaBases, baseURL)
	}
}

// NewMediaService creates a MediaService. A nil storage disables uploads; a nil fetcher stores
// pasted cover links as they are instead of downloading them. processor converts every new cover
// and photo to WebP; nil stores photos as they came.
func NewMediaService(
	repo ArchiveRepository,
	logger *slog.Logger,
	storage MediaStorage,
	publicBaseURL string,
	fetcher ImageFetcher,
	processor ImageProcessor,
	opts ...MediaOption,
) *MediaService {
	s := &MediaService{
		repo:       repo,
		logger:     logger,
		storage:    storage,
		mediaBases: []string{publicBaseURL},
		fetcher:    fetcher,
		processor:  processor,
	}
	for _, opt := range opts {
		opt(s)
	}

	return s
}

// PresignVideoUpload validates the announced video file and returns a direct-upload URL.
func (s *MediaService) PresignVideoUpload(ctx context.Context, req UploadRequest) (*PresignedUpload, error) {
	const fc = "mediaService_PresignVideoUpload"

	upload, err := s.presignUpload(ctx, videoUploads, req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return upload, nil
}

// PresignImageUpload validates the announced image file and returns a direct-upload URL.
func (s *MediaService) PresignImageUpload(ctx context.Context, req UploadRequest) (*PresignedUpload, error) {
	const fc = "mediaService_PresignImageUpload"

	upload, err := s.presignUpload(ctx, imageUploads, req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return upload, nil
}

// UploadImage stores a photo sent through the server as a pending upload: the way in when the
// browser cannot reach the cloud storage itself. Its bytes tell the type, not its name.
func (s *MediaService) UploadImage(ctx context.Context, upload CoverUpload) (*PendingImage, error) {
	const fc = "mediaService_UploadImage"

	photo, err := s.readUploadedPhoto(upload)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	key := newPendingKey(imageUploads.pendingPrefix, photo.ext)
	objectURL, err := s.uploadPhoto(ctx, key, photo)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return &PendingImage{Key: key, OnServer: s.isOnServer(objectURL)}, nil
}

// ListArchiveImages returns a page of the photos kept in the storage (article covers, article
// photos and archive uploads) whose article title, caption or author contains query. Without
// storage it is empty.
func (s *MediaService) ListArchiveImages(
	ctx context.Context,
	page int,
	limit int,
	query string,
) (*ArchiveImagesResult, error) {
	const fc = "mediaService_ListArchiveImages"

	limit, err := normalizePage(page, limit)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	query = strings.TrimSpace(query)
	if utf8.RuneCountInString(query) > MaxArchiveQueryLen {
		reason := fmt.Sprintf("the search query must be at most %d characters", MaxArchiveQueryLen)

		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("q", reason))
	}

	result := &ArchiveImagesResult{Items: []*models.ArchiveImage{}, Page: page, Limit: limit}
	var prefixes []string
	for _, base := range s.mediaBases {
		if base != "" {
			prefixes = append(prefixes, strings.TrimRight(base, "/")+"/")
		}
	}
	if s.storage == nil || len(prefixes) == 0 {
		return result, nil
	}

	// One extra row reveals whether a next page exists.
	items, err := s.repo.ListArchiveImages(ctx, prefixes, query, limit+1, (page-1)*limit)
	if err != nil {
		s.logFailure(ctx, "failed to list archive images", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	if len(items) > limit {
		items, result.HasMore = items[:limit], true
	}
	result.Items = items

	return result, nil
}

// AddArchiveImage converts a photo like an article one, stores it and lists it in the archive.
func (s *MediaService) AddArchiveImage(ctx context.Context, upload ArchiveUpload) (*AddedArchiveImage, error) {
	const fc = "mediaService_AddArchiveImage"

	image := &models.ArchiveImage{
		Kind:    models.ArchiveKindUpload,
		Caption: strings.TrimSpace(upload.Caption),
		Author:  strings.TrimSpace(upload.Author),
	}
	if utf8.RuneCountInString(image.Caption) > MaxCaptionLen {
		reason := fmt.Sprintf("caption must be at most %d characters", MaxCaptionLen)

		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("caption", reason))
	}
	if utf8.RuneCountInString(image.Author) > MaxAuthorLen {
		reason := fmt.Sprintf("author must be at most %d characters", MaxAuthorLen)

		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("author", reason))
	}

	var photo *coverImage
	var err error
	field := "file"
	if link := strings.TrimSpace(upload.Link); link != "" {
		field = "url"
		photo, err = s.readLinkedPhoto(ctx, link)
	} else {
		photo, err = s.readUploadedPhoto(upload.File)
	}
	if err != nil {
		s.logFailure(ctx, "failed to read an archive photo", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	if photo, err = s.toWebP(photo, field, ImageProcessor.FitToWebP); err != nil {
		s.logFailure(ctx, "failed to convert an archive photo", fc, err)

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	key := newPendingKey(archiveKeyPrefix, photo.ext)
	if image.URL, err = s.uploadPhoto(ctx, key, photo); err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	// A request cancelled halfway must leave neither a row without its file nor a file without a row.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), archiveSaveTimeout)
	defer cancel()
	if err := s.repo.AddArchiveImage(saveCtx, image); err != nil {
		s.logFailure(ctx, "failed to save an archive photo", fc, err)
		s.deleteRejectedUpload(context.WithoutCancel(ctx), storedKey(image.URL, key, s.mediaBases))

		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return &AddedArchiveImage{Image: image, OnServer: s.isOnServer(image.URL)}, nil
}

// readLinkedPhoto gets the photo behind a link: a stored cover, photo or archive upload is read
// from the storage, any other web link is downloaded.
func (s *MediaService) readLinkedPhoto(ctx context.Context, link string) (*coverImage, error) {
	const fc = "mediaService_readLinkedPhoto"

	if s.storage == nil {
		return nil, fmt.Errorf("%s: %w: media storage is not configured", fc, errs.ErrServiceUnavailable)
	}
	if key, stored := s.archiveKey(link); stored {
		return s.downloadArchive(ctx, key, "url")
	}
	if !isHTTPURL(link) {
		reason := "the photo link must be an http(s) address"

		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("url", reason))
	}
	if s.fetcher == nil {
		return nil, fmt.Errorf("%s: %w: photo links are not supported", fc, errs.ErrServiceUnavailable)
	}

	photo, err := s.fetchPhoto(ctx, link, "url")
	if errors.Is(err, errs.ErrPayloadTooLarge) {
		reason := fmt.Sprintf("image exceeds %d MB", MaxCoverBytes>>20)

		return nil, fmt.Errorf("%s: %w: %w", fc, errs.NewValidationError("url", reason), err)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	return photo, nil
}

// DeleteArchiveImage removes a photo added to the archive itself and then its stored file.
// Articles that picked it keep their own copies.
func (s *MediaService) DeleteArchiveImage(ctx context.Context, link string) error {
	const fc = "mediaService_DeleteArchiveImage"

	link = strings.TrimSpace(link)
	if link == "" {
		return fmt.Errorf("%s: %w", fc, errs.NewValidationError("url", "the photo link is required"))
	}
	// A request cancelled halfway must not leave a file without its row.
	deleteCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), archiveSaveTimeout)
	defer cancel()
	if err := s.repo.DeleteArchiveImage(deleteCtx, link); err != nil {
		s.logFailure(ctx, "failed to delete an archive photo", fc, err)

		return fmt.Errorf("%s: %w", fc, err)
	}
	if key, owned := s.ownedMediaKey(link, archiveKeyPrefix); owned {
		s.deleteObjects(deleteCtx, fc, []string{key})
	}

	return nil
}

// prepare validates the requested media before any write. current is the article's stored
// media, empty on create.
func (s *MediaService) prepare(ctx context.Context, input MediaInput, current models.Media) (mediaPlan, error) {
	const fc = "mediaService_prepare"

	cover, err := s.prepareCover(ctx, input, current.Cover.URL)
	if err != nil {
		return mediaPlan{}, fmt.Errorf("%s: cover: %w", fc, err)
	}
	video, err := s.prepareVideo(ctx, input, current.Video)
	if err != nil {
		return mediaPlan{}, fmt.Errorf("%s: video: %w", fc, err)
	}
	images, err := s.prepareImages(ctx, input.Images, current.Images)
	if err != nil {
		return mediaPlan{}, fmt.Errorf("%s: images: %w", fc, err)
	}

	coverURL := input.CoverURL
	if cover != nil || coverURL == "" {
		coverURL = current.Cover.URL
	}
	known := models.Media{
		Cover: models.Photo{URL: coverURL, Caption: input.CoverCaption, Author: input.CoverAuthor},
		Video: video.video,
	}

	return mediaPlan{media: known, cover: cover, video: video, images: images}, nil
}

// store puts the planned cover, video and images in place and returns the article's media with
// the objects it created. A failed step removes the objects stored so far.
func (s *MediaService) store(ctx context.Context, slug string, plan mediaPlan) (models.Media, storedMedia, error) {
	const fc = "mediaService_store"

	media := plan.media
	var stored storedMedia
	if plan.cover != nil {
		key, url, err := s.uploadCover(ctx, slug, plan.cover)
		if err != nil {
			return models.Media{}, storedMedia{}, fmt.Errorf("%s: %w", fc, err)
		}
		stored.coverKey = key
		media.Cover.URL = url
	}

	if plan.video.pendingKey != "" {
		key, url, err := s.copyPending(ctx, videoUploads, slug, plan.video.pendingKey, plan.video.ext)
		if err != nil {
			s.discard(ctx, stored)

			return models.Media{}, storedMedia{}, fmt.Errorf("%s: %w", fc, err)
		}
		stored.videoKey = key
		media.Video = &models.Video{Kind: models.VideoKindFile, URL: url, Caption: plan.video.caption}
	}

	images, imageKeys, err := s.storeImages(ctx, slug, plan.images)
	stored.imageKeys = imageKeys
	if err != nil {
		s.discard(ctx, stored)

		return models.Media{}, storedMedia{}, fmt.Errorf("%s: %w", fc, err)
	}
	media.Images = images

	return media, stored, nil
}

// discard removes objects stored for a save that did not happen.
func (s *MediaService) discard(ctx context.Context, stored storedMedia) {
	const fc = "mediaService_discard"

	var orphans []string
	if stored.coverKey != "" {
		orphans = append(orphans, stored.coverKey)
	}
	orphans = append(orphans, stored.imageKeys...)
	if stored.videoKey != "" {
		orphans = append(orphans, stored.videoKey)
	}
	s.deleteObjects(ctx, fc, orphans)
}

// release deletes what a successful save made obsolete: the replaced cover, video and dropped
// images of previous (empty on create) and the copied pending uploads.
func (s *MediaService) release(
	ctx context.Context,
	previous models.Media,
	saved models.Media,
	stored storedMedia,
	plan mediaPlan,
) {
	const fc = "mediaService_release"

	var obsolete []string
	oldCover, owned := s.ownedMediaKey(previous.Cover.URL, coverKeyPrefix)
	if owned && stored.coverKey != "" && oldCover != stored.coverKey {
		obsolete = append(obsolete, oldCover)
	}
	oldVideo, owned := s.ownedVideoKey(previous.Video)
	if owned && (saved.Video == nil || saved.Video.URL != previous.Video.URL) {
		obsolete = append(obsolete, oldVideo)
	}
	dropped := slices.DeleteFunc(slices.Clone(previous.Images), func(old models.Photo) bool {
		return slices.ContainsFunc(saved.Images, func(photo models.Photo) bool { return photo.URL == old.URL })
	})
	obsolete = append(obsolete, s.ownedImageKeys(dropped)...)
	if plan.video.pendingKey != "" {
		obsolete = append(obsolete, plan.video.pendingKey)
	}
	for _, item := range plan.images {
		if item.pendingKey != "" {
			obsolete = append(obsolete, item.pendingKey)
		}
	}
	s.deleteObjects(ctx, fc, obsolete)
}

// deleteOwned deletes the cover, images and video a removed article owned.
func (s *MediaService) deleteOwned(ctx context.Context, media models.Media) {
	const fc = "mediaService_deleteOwned"

	var keys []string
	if key, owned := s.ownedMediaKey(media.Cover.URL, coverKeyPrefix); owned {
		keys = append(keys, key)
	}
	keys = append(keys, s.ownedImageKeys(media.Images)...)
	if key, owned := s.ownedVideoKey(media.Video); owned {
		keys = append(keys, key)
	}
	s.deleteObjects(ctx, fc, keys)
}

// presignUpload validates the announced file of kind and returns a direct-upload URL.
func (s *MediaService) presignUpload(
	ctx context.Context,
	kind uploadKind,
	req UploadRequest,
) (*PresignedUpload, error) {
	const fc = "mediaService_presignUpload"

	ext, ok := kind.extByMIME[req.ContentType]
	if !ok {
		reason := kind.noun + " must be " + kind.typesHint

		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("content_type", reason))
	}
	if req.Size <= 0 || req.Size > kind.maxBytes {
		reason := fmt.Sprintf("%s size must be between 1 byte and %d MB", kind.noun, kind.maxBytes>>20)

		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("size", reason))
	}
	if s.storage == nil {
		return nil, fmt.Errorf("%s: %w: media storage is not configured", fc, errs.ErrServiceUnavailable)
	}

	key := newPendingKey(kind.pendingPrefix, ext)
	expiresAt := time.Now().UTC().Add(VideoUploadTTL)
	uploadURL, err := s.storage.PresignPut(ctx, key, req.ContentType, req.Size, VideoUploadTTL)
	if err != nil {
		err = fmt.Errorf("%s: %w: %w", fc, errs.ErrServiceUnavailable, err)
		s.logFailure(ctx, "failed to presign news "+kind.noun+" upload", fc, err)

		return nil, err
	}

	return &PresignedUpload{Key: key, UploadURL: uploadURL, ExpiresAt: expiresAt}, nil
}

// readUploadedPhoto reads a photo sent through the server; its bytes tell the type, not its name.
func (s *MediaService) readUploadedPhoto(upload CoverUpload) (*coverImage, error) {
	const fc = "mediaService_readUploadedPhoto"

	if s.storage == nil {
		return nil, fmt.Errorf("%s: %w: media storage is not configured", fc, errs.ErrServiceUnavailable)
	}
	if upload.Body == nil {
		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("file", "file is empty"))
	}
	data, err := io.ReadAll(io.LimitReader(upload.Body, imageUploads.maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%s: read photo: %w", fc, err)
	}
	if int64(len(data)) > imageUploads.maxBytes {
		return nil, fmt.Errorf("%s: %w: photo exceeds %d bytes", fc, errs.ErrPayloadTooLarge, imageUploads.maxBytes)
	}
	mime := http.DetectContentType(data)
	ext, ok := imageExtForMIME(mime)
	if !ok {
		reason := imageUploads.noun + " must be " + imageUploads.typesHint

		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("file", reason))
	}

	return &coverImage{data: data, ext: ext, contentType: mime}, nil
}

// uploadPhoto stores a photo under key and returns its public URL.
func (s *MediaService) uploadPhoto(ctx context.Context, key string, photo *coverImage) (string, error) {
	const fc = "mediaService_uploadPhoto"

	objectURL, err := s.storage.Upload(ctx, key, bytes.NewReader(photo.data), photo.contentType)
	if err != nil {
		if !errors.Is(err, errs.ErrInvalidInput) && !errors.Is(err, errs.ErrPayloadTooLarge) {
			err = fmt.Errorf("%w: %w", errs.ErrServiceUnavailable, err)
		}
		s.logFailure(ctx, "failed to store an uploaded photo", fc, err)

		return "", fmt.Errorf("%s: upload %s: %w", fc, key, err)
	}

	return objectURL, nil
}

// isOnServer reports a photo the server keeps while the cloud storage is unavailable.
func (s *MediaService) isOnServer(objectURL string) bool {
	_, onServer := storageKey(objectURL, []string{s.serverBase})

	return onServer
}

// logFailure logs unexpected failures with fc; client errors stay quiet.
func (s *MediaService) logFailure(ctx context.Context, msg string, fc string, err error) {
	if errors.Is(err, errs.ErrInvalidInput) ||
		errors.Is(err, errs.ErrPayloadTooLarge) ||
		errors.Is(err, errs.ErrConflict) ||
		errors.Is(err, errs.ErrArchiveImageNotFound) {
		return
	}

	s.logger.ErrorContext(ctx, msg, "fc", fc, "error", err)
}

// toWebP converts an accepted photo into the stored WebP with one of the processor's methods;
// without a processor the photo is kept as it came. A photo that cannot be decoded is a
// validation error on field.
func (s *MediaService) toWebP(
	photo *coverImage,
	field string,
	convert func(ImageProcessor, []byte) ([]byte, error),
) (*coverImage, error) {
	const fc = "mediaService_toWebP"

	if s.processor == nil {
		return photo, nil
	}

	data, err := convert(s.processor, photo.data)
	switch {
	case errors.Is(err, imgconverter.ErrUnsupportedImage), errors.Is(err, imgconverter.ErrImageTooLarge):
		reason := fmt.Sprintf("image cannot be read, exceeds %d megapixels or has a side over %d pixels",
			imgconverter.MaxPixels/1_000_000, imgconverter.MaxSide)

		return nil, fmt.Errorf("%s: %w: %w", fc, errs.NewValidationError(field, reason), err)
	case err != nil:
		return nil, fmt.Errorf("%s: %w: %w", fc, errs.ErrServiceUnavailable, err)
	}

	return &coverImage{data: data, ext: "webp", contentType: "image/webp"}, nil
}

// deleteRejectedUpload drops a verified pending upload whose content was rejected.
func (s *MediaService) deleteRejectedUpload(ctx context.Context, key string) {
	const fc = "mediaService_deleteRejectedUpload"

	if err := s.storage.Delete(ctx, key); err != nil {
		s.logger.ErrorContext(ctx, "failed to delete rejected news upload", "fc", fc, "key", key, "error", err)
	}
}

// prepareCover reads and validates the cover before any write. A newly pasted
// external image URL is downloaded and becomes the cover; currentURL (the
// article's stored cover, empty on create) is kept as is, unless the editor gave the
// stored cover a new file name: then it is moved. Nil means no new cover.
func (s *MediaService) prepareCover(ctx context.Context, input MediaInput, currentURL string) (*coverImage, error) {
	const fc = "mediaService_prepareCover"

	name, err := normalizeFileName(input.CoverFileName, "cover_file_name")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	var cover *coverImage
	field := "cover"
	ownKey, ownCover := s.ownedMediaKey(currentURL, coverKeyPrefix)
	archiveKey, fromArchive := s.archiveKey(input.CoverURL)
	switch {
	case input.Cover != nil:
		cover, err = readCover(input.Cover)
	case fromArchive && input.CoverURL != currentURL:
		// Another article's photo is copied: a shared object would be deleted with either article.
		field = "cover_url"
		cover, err = s.downloadArchive(ctx, archiveKey, field)
	case s.fetcher != nil && input.CoverURL != currentURL && s.isExternalImageURL(input.CoverURL):
		field = "cover_url"
		cover, err = s.fetchPhoto(ctx, input.CoverURL, field)
	case ownCover && input.CoverURL == currentURL && name != "" && name != storedFileName(ownKey):
		field = "cover_file_name"
		cover, err = s.downloadArchive(ctx, ownKey, field)
	default:
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	if s.storage == nil {
		return nil, fmt.Errorf("%s: %w: media storage is not configured", fc, errs.ErrServiceUnavailable)
	}

	if cover, err = s.toWebP(cover, field, ImageProcessor.ToWebP); err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	cover.name = name

	return cover, nil
}

// prepareVideo validates the requested video before any write. current is the
// article's stored video (nil on create); its file URL keeps the file in place.
// The caption always comes from the request.
func (s *MediaService) prepareVideo(ctx context.Context, input MediaInput, current *models.Video) (videoChange, error) {
	const fc = "mediaService_prepareVideo"

	if key := strings.TrimSpace(input.VideoKey); key != "" {
		ext, err := s.inspectPending(ctx, videoUploads, key)
		if err != nil {
			return videoChange{}, fmt.Errorf("%s: %w", fc, err)
		}

		return videoChange{pendingKey: key, ext: ext, caption: input.VideoCaption}, nil
	}

	raw := strings.TrimSpace(input.VideoURL)
	switch {
	case raw == "":
		return videoChange{}, nil
	case current != nil && current.Kind == models.VideoKindFile && raw == current.URL:
		return videoChange{video: &models.Video{Kind: current.Kind, URL: raw, Caption: input.VideoCaption}}, nil
	case s.isStorageURL(raw):
		reason := "only the article's current video file can be kept"

		return videoChange{}, fmt.Errorf("%s: %w", fc, errs.NewValidationError("video_url", reason))
	}

	embedURL, ok := normalizeEmbedURL(raw)
	if !ok {
		reason := "video link must be a YouTube or Vimeo video"

		return videoChange{}, fmt.Errorf("%s: %w", fc, errs.NewValidationError("video_url", reason))
	}

	video := &models.Video{Kind: models.VideoKindEmbed, URL: embedURL, Caption: input.VideoCaption}

	return videoChange{video: video}, nil
}

// prepareImages validates the requested image list before any write. current is
// the article's stored list (nil on create). A nil request list means "keep the
// current images"; an empty one clears them.
func (s *MediaService) prepareImages(
	ctx context.Context,
	requested []ImageInput,
	current []models.Photo,
) ([]imageItem, error) {
	const fc = "mediaService_prepareImages"

	if requested == nil {
		items := make([]imageItem, 0, len(current))
		for _, photo := range current {
			items = append(items, imageItem{keepURL: photo.URL, caption: photo.Caption, author: photo.Author})
		}

		return items, nil
	}

	items, err := s.classifyImages(requested, current)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}

	for i := range items {
		// Conversion cannot be interrupted, so a cancelled save stops between images.
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("%s: %w", fc, err)
		}

		switch {
		case items[i].pendingKey != "":
			items[i].ext, err = s.inspectPending(ctx, imageUploads, items[i].pendingKey)
			// A named photo is uploaded from its bytes: a conditional put never overwrites a file.
			if err == nil && (s.processor != nil || items[i].name != "") {
				items[i].image, err = s.downloadPending(ctx, items[i].pendingKey)
			}
			if err == nil && items[i].image != nil {
				items[i].image.ext = items[i].ext
				items[i].image.contentType, _ = ImageMIMEForExt(items[i].ext)
			}
		case items[i].link != "":
			items[i].image, err = s.fetchPhoto(ctx, items[i].link, imageUploads.field)
		case items[i].archiveKey != "":
			items[i].image, err = s.downloadArchive(ctx, items[i].archiveKey, imageUploads.field)
		}
		if err == nil && items[i].image != nil {
			items[i].image, err = s.toWebP(items[i].image, imageUploads.field, ImageProcessor.FitToWebP)
			if _, invalid := errors.AsType[*errs.ValidationError](err); invalid && items[i].pendingKey != "" {
				s.deleteRejectedUpload(ctx, items[i].pendingKey)
			}
		}
		if err == nil && items[i].image != nil {
			items[i].image.name = items[i].name
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", fc, err)
		}
	}

	return items, nil
}

// uploadCover stores cover under a fresh key, or under its chosen name, and returns the key
// and its public URL. Storage failures other than rejected content are reported as unavailable.
func (s *MediaService) uploadCover(ctx context.Context, slug string, cover *coverImage) (string, string, error) {
	const fc = "mediaService_uploadCover"

	var key, url string
	var err error
	if cover.name != "" {
		key, url, err = uploadNamed(ctx, s.storage.Upload, coverKeyPrefix, cover, "cover_file_name")
	} else {
		key = newArticleKey(coverKeyPrefix, slug, cover.ext)
		url, err = s.storage.Upload(ctx, key, bytes.NewReader(cover.data), cover.contentType)
	}
	if err != nil {
		if !errors.Is(err, errs.ErrInvalidInput) && !errors.Is(err, errs.ErrPayloadTooLarge) {
			err = fmt.Errorf("%w: %w", errs.ErrServiceUnavailable, err)
		}

		return "", "", fmt.Errorf("%s: upload %s: %w", fc, key, err)
	}

	return storedKey(url, key, s.mediaBases), url, nil
}

// copyPending copies a checked pending upload under the article's own key and
// returns that key and its public URL.
func (s *MediaService) copyPending(
	ctx context.Context,
	kind uploadKind,
	slug string,
	pendingKey string,
	ext string,
) (string, string, error) {
	const fc = "mediaService_copyPending"

	key := newArticleKey(kind.articlePrefix, slug, ext)
	objectURL, err := s.storage.Copy(ctx, pendingKey, key)
	switch {
	case errors.Is(err, errs.ErrObjectNotFound):
		reason := "uploaded " + kind.noun + " not found"

		return "", "", fmt.Errorf("%s: %w", fc, errs.NewValidationError(kind.field, reason))
	case err != nil:
		return "", "", fmt.Errorf("%s: copy %s: %w: %w", fc, pendingKey, errs.ErrServiceUnavailable, err)
	}

	return storedKey(objectURL, key, s.mediaBases), objectURL, nil
}

// storeImages puts every new image in place and returns the article's images in request order
// plus the keys of the objects it created.
func (s *MediaService) storeImages(
	ctx context.Context,
	slug string,
	items []imageItem,
) ([]models.Photo, []string, error) {
	const fc = "mediaService_storeImages"

	photos := make([]models.Photo, 0, len(items))
	var created []string
	for _, item := range items {
		photo := models.Photo{URL: item.keepURL, Caption: item.caption, Author: item.author}
		var key string
		var err error
		switch {
		case item.pendingKey != "" && item.image == nil:
			key, photo.URL, err = s.copyPending(ctx, imageUploads, slug, item.pendingKey, item.ext)
		case item.image != nil && item.image.name != "":
			key, photo.URL, err = uploadNamed(
				ctx, s.storage.Upload, imageUploads.articlePrefix, item.image, imageUploads.field,
			)
		case item.image != nil:
			key = newArticleKey(imageUploads.articlePrefix, slug, item.image.ext)
			photo.URL, err = s.storage.Upload(ctx, key, bytes.NewReader(item.image.data), item.image.contentType)
		}
		if err != nil {
			if !errors.Is(err, errs.ErrInvalidInput) && !errors.Is(err, errs.ErrPayloadTooLarge) &&
				!errors.Is(err, errs.ErrServiceUnavailable) {
				err = fmt.Errorf("%w: %w", errs.ErrServiceUnavailable, err)
			}

			return nil, created, fmt.Errorf("%s: store %s: %w", fc, key, err)
		}
		if key != "" {
			created = append(created, storedKey(photo.URL, key, s.mediaBases))
		}
		photos = append(photos, photo)
	}

	return photos, created, nil
}

// deleteObjects deletes stored files; a failure is logged under the caller's fc and leaves an
// orphan file, never a broken article.
func (s *MediaService) deleteObjects(ctx context.Context, fc string, keys []string) {
	for _, key := range keys {
		if err := s.storage.Delete(ctx, key); err != nil {
			s.logger.ErrorContext(ctx, "failed to delete news media", "fc", fc, "key", key, "error", err)
		}
	}
}

// ownedMediaKey extracts the storage key of an object the article owns under prefix.
// Unsafe key shapes never qualify, and without media storage nothing is owned.
func (s *MediaService) ownedMediaKey(objectURL string, prefix string) (string, bool) {
	if s.storage == nil {
		return "", false
	}

	return ownedKey(objectURL, prefix, s.mediaBases)
}

// ownedVideoKey extracts the storage key of an article's own video file.
func (s *MediaService) ownedVideoKey(video *models.Video) (string, bool) {
	if video == nil || video.Kind != models.VideoKindFile {
		return "", false
	}

	return s.ownedMediaKey(video.URL, videoUploads.articlePrefix)
}

// ownedImageKeys lists the storage keys of the images an article owns.
func (s *MediaService) ownedImageKeys(images []models.Photo) []string {
	var keys []string
	for _, photo := range images {
		if key, owned := s.ownedMediaKey(photo.URL, imageUploads.articlePrefix); owned {
			keys = append(keys, key)
		}
	}

	return keys
}

// archiveKey extracts the storage key of a stored cover, article photo or archive upload, which
// any article may copy; it needs media storage to read the object.
func (s *MediaService) archiveKey(objectURL string) (string, bool) {
	for _, prefix := range []string{coverKeyPrefix, imageUploads.articlePrefix, archiveKeyPrefix} {
		if key, ok := s.ownedMediaKey(objectURL, prefix); ok {
			return key, true
		}
	}

	return "", false
}

// downloadArchive reads another article's stored photo so this article gets its own copy;
// a photo that is gone or unreadable is a validation error on field.
func (s *MediaService) downloadArchive(ctx context.Context, key string, field string) (*coverImage, error) {
	const fc = "mediaService_downloadArchive"

	data, err := s.storage.Download(ctx, key, MaxCoverBytes)
	switch {
	case errors.Is(err, errs.ErrObjectNotFound):
		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError(field, "the archive photo no longer exists"))
	case errors.Is(err, errs.ErrPayloadTooLarge):
		reason := fmt.Sprintf("image exceeds %d MB", MaxCoverBytes>>20)

		return nil, fmt.Errorf("%s: %w: %w", fc, errs.NewValidationError(field, reason), err)
	case err != nil:
		return nil, fmt.Errorf("%s: download %s: %w: %w", fc, key, errs.ErrServiceUnavailable, err)
	}

	mime := http.DetectContentType(data)
	ext, ok := imageExtForMIME(mime)
	if !ok {
		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError(field, "the archive photo is not a supported image"))
	}

	return &coverImage{data: data, ext: ext, contentType: mime}, nil
}

// isExternalImageURL reports pasted links pointing outside our bucket.
func (s *MediaService) isExternalImageURL(raw string) bool {
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return false
	}
	_, owned := s.ownedMediaKey(raw, coverKeyPrefix)

	return !owned
}

// fetchPhoto downloads an image link and checks it is a supported image; another type is a
// validation error on field.
func (s *MediaService) fetchPhoto(ctx context.Context, link string, field string) (*coverImage, error) {
	const fc = "mediaService_fetchPhoto"

	data, mime, err := s.fetcher.Fetch(ctx, link)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	if len(data) > MaxCoverBytes {
		return nil, fmt.Errorf("%s: %w: image exceeds %d bytes", fc, errs.ErrPayloadTooLarge, MaxCoverBytes)
	}

	ext, ok := imageExtForMIME(mime)
	if !ok {
		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError(field, "unsupported image type "+mime))
	}

	return &coverImage{data: data, ext: ext, contentType: mime}, nil
}

// inspectPending checks that a pending upload of kind exists, fits the size cap and
// really is what its key extension claims; the client's MIME is not trusted.
// It returns the extension. A rejected existing upload is deleted right away.
func (s *MediaService) inspectPending(ctx context.Context, kind uploadKind, key string) (string, error) {
	const fc = "mediaService_inspectPending"

	match := kind.pendingKey.FindStringSubmatch(key)
	if match == nil {
		return "", fmt.Errorf("%s: %w", fc, errs.NewValidationError(kind.field, "unknown upload key"))
	}
	if s.storage == nil {
		return "", fmt.Errorf("%s: %w: media storage is not configured", fc, errs.ErrServiceUnavailable)
	}

	size, head, err := s.storage.Inspect(ctx, key, uploadSniffLen)
	switch {
	case errors.Is(err, errs.ErrObjectNotFound):
		reason := "uploaded " + kind.noun + " not found"

		return "", fmt.Errorf("%s: %w", fc, errs.NewValidationError(kind.field, reason))
	case err != nil:
		return "", fmt.Errorf("%s: %w: %w", fc, errs.ErrServiceUnavailable, err)
	}

	ext := match[1]
	var reason string
	switch {
	case size > kind.maxBytes:
		reason = fmt.Sprintf("%s exceeds %d MB", kind.noun, kind.maxBytes>>20)
	case kind.sniff(head) != kind.mimeByExt[ext]:
		reason = "uploaded file is not a valid " + ext + " " + kind.noun
	}
	if reason == "" {
		return ext, nil
	}

	// The key is a verified pending upload, so the rejected file is safe to drop now.
	s.deleteRejectedUpload(ctx, key)

	return "", fmt.Errorf("%s: %w", fc, errs.NewValidationError(kind.field, reason))
}

// isStorageURL reports links pointing into our public storage.
func (s *MediaService) isStorageURL(raw string) bool {
	return slices.ContainsFunc(s.mediaBases, func(base string) bool {
		return base != "" && strings.HasPrefix(raw, strings.TrimRight(base, "/")+"/")
	})
}

// classifyImages sorts every requested entry into its source without touching
// storage, so malformed lists are rejected before any I/O.
func (s *MediaService) classifyImages(requested []ImageInput, current []models.Photo) ([]imageItem, error) {
	const fc = "mediaService_classifyImages"

	if len(requested) > MaxImages {
		reason := fmt.Sprintf("at most %d images are allowed", MaxImages)

		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("images", reason))
	}

	items := make([]imageItem, 0, len(requested))
	seen := make(map[string]bool, len(requested))
	needsMedia, needsFetch := false, false
	for _, image := range requested {
		entry := strings.TrimSpace(image.URL)
		if seen[entry] {
			return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("images", "the same image is listed twice"))
		}
		seen[entry] = true
		name, err := normalizeFileName(image.FileName, imageUploads.field)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", fc, err)
		}

		item := imageItem{name: name, caption: image.Caption, author: image.Author}
		kept := entry != "" && slices.ContainsFunc(current, func(photo models.Photo) bool { return photo.URL == entry })
		archiveKey, fromArchive := s.archiveKey(entry)
		ownKey, own := s.ownedMediaKey(entry, imageUploads.articlePrefix)
		switch {
		case imageUploads.pendingKey.MatchString(entry):
			item.pendingKey = entry
			needsMedia = true
		case kept && own && name != "" && name != storedFileName(ownKey):
			// A stored photo given a new name moves: copied under it, the old file released after the save.
			item.archiveKey = ownKey
			needsMedia = true
		case kept:
			item.keepURL = entry
		case fromArchive:
			item.archiveKey = archiveKey
			needsMedia = true
		case s.isStorageURL(entry):
			reason := "only the article's own images can be kept"

			return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("images", reason))
		case isHTTPURL(entry):
			item.link = entry
			needsMedia, needsFetch = true, true
		default:
			reason := "each image must be an uploaded file or an image link"

			return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError("images", reason))
		}
		items = append(items, item)
	}

	if needsMedia && s.storage == nil {
		return nil, fmt.Errorf("%s: %w: media storage is not configured", fc, errs.ErrServiceUnavailable)
	}
	if needsFetch && s.fetcher == nil {
		return nil, fmt.Errorf("%s: %w: image links cannot be downloaded", fc, errs.ErrServiceUnavailable)
	}

	return items, nil
}

// downloadPending reads a checked pending image upload so it can be converted.
func (s *MediaService) downloadPending(ctx context.Context, key string) (*coverImage, error) {
	const fc = "mediaService_downloadPending"

	data, err := s.storage.Download(ctx, key, imageUploads.maxBytes)
	switch {
	case errors.Is(err, errs.ErrObjectNotFound):
		return nil, fmt.Errorf("%s: %w", fc, errs.NewValidationError(imageUploads.field, "uploaded image not found"))
	case errors.Is(err, errs.ErrPayloadTooLarge):
		reason := fmt.Sprintf("image exceeds %d MB", imageUploads.maxBytes>>20)

		return nil, fmt.Errorf("%s: %w: %w", fc, errs.NewValidationError(imageUploads.field, reason), err)
	case err != nil:
		return nil, fmt.Errorf("%s: download %s: %w: %w", fc, key, errs.ErrServiceUnavailable, err)
	}

	return &coverImage{data: data}, nil
}

// newPendingKey names a fresh direct-upload object under prefix.
func newPendingKey(prefix string, ext string) string {
	id := make([]byte, pendingIDBytes)
	_, _ = rand.Read(id) // crypto/rand.Read never fails; it aborts the program instead.

	return prefix + hex.EncodeToString(id) + "." + ext
}

// storedKey is the key an upload ended up under: the storage may change the requested one,
// and its URL tells which. A URL outside baseURLs leaves the requested key.
func storedKey(objectURL string, requested string, baseURLs []string) string {
	if key, ok := storageKey(objectURL, baseURLs); ok {
		return key
	}

	return requested
}

// imageExtForMIME maps a sniffed MIME type onto the canonical key extension.
func imageExtForMIME(mime string) (string, bool) {
	ext, ok := imageExtByMIME[mime]

	return ext, ok
}

// storageKey cuts the key out of objectURL when it points under one of baseURLs.
func storageKey(objectURL string, baseURLs []string) (string, bool) {
	for _, base := range baseURLs {
		if base == "" {
			continue
		}
		escaped, ok := strings.CutPrefix(objectURL, strings.TrimRight(base, "/")+"/")
		if !ok {
			continue
		}
		key, err := url.PathUnescape(escaped)

		return key, err == nil && key != ""
	}

	return "", false
}

// normalizeFileName checks a stored file name the editor typed, kept as typed apart from
// surrounding spaces and a typed image extension; empty means an automatic name.
func normalizeFileName(raw string, field string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", nil
	}
	if strings.HasPrefix(name, ".") {
		return "", errs.NewValidationError(field, "the file name may not start with a dot")
	}
	if dot := strings.LastIndex(name, "."); dot > 0 {
		if _, ok := ImageMIMEForExt(name[dot+1:]); ok {
			name = strings.TrimSpace(name[:dot])
		}
	}

	switch {
	case utf8.RuneCountInString(name) > MaxFileNameLen:
		reason := fmt.Sprintf("the file name must be at most %d characters", MaxFileNameLen)

		return "", errs.NewValidationError(field, reason)
	case !utf8.ValidString(name), strings.Contains(name, ".."), strings.ContainsAny(name, `/\?#%"<>|*`),
		strings.ContainsFunc(name, unicode.IsControl):
		return "", errs.NewValidationError(field, `the file name may not contain / \ ? # % " < > | * or ..`)
	}

	return name, nil
}

// readCover reads an uploaded cover and checks that its content is an image
// matching the filename extension; the client's MIME type is not trusted.
func readCover(upload *CoverUpload) (*coverImage, error) {
	ext, err := coverExt(upload.Filename)
	if err != nil {
		return nil, err
	}
	if upload.Body == nil {
		return nil, errs.NewValidationError("cover", "file is empty")
	}

	data, err := io.ReadAll(io.LimitReader(upload.Body, MaxCoverBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read cover: %w", err)
	}
	if len(data) > MaxCoverBytes {
		return nil, fmt.Errorf("%w: cover exceeds %d bytes", errs.ErrPayloadTooLarge, MaxCoverBytes)
	}

	sniffed := http.DetectContentType(data)
	want, _ := ImageMIMEForExt(ext)
	if sniffed != want {
		return nil, errs.NewValidationError("cover", "file extension "+ext+" does not match content "+sniffed)
	}

	return &coverImage{data: data, ext: ext, contentType: sniffed}, nil
}

// storedFileName is the file name of a storage key: its last segment without the extension.
func storedFileName(key string) string {
	base := path.Base(key)

	return strings.TrimSuffix(base, path.Ext(base))
}

// normalizeEmbedURL maps a YouTube or Vimeo link onto its canonical player URL.
func normalizeEmbedURL(raw string) (string, bool) {
	link, err := url.Parse(raw)
	if err != nil || (link.Scheme != "https" && link.Scheme != "http") {
		return "", false
	}

	host := strings.ToLower(link.Hostname())
	host = strings.TrimPrefix(strings.TrimPrefix(host, "www."), "m.")
	path := strings.TrimSuffix(link.Path, "/")

	var id string
	switch host {
	case "youtube.com", "youtube-nocookie.com":
		switch {
		case path == "/watch":
			id = link.Query().Get("v")
		case strings.HasPrefix(path, "/shorts/"):
			id = strings.TrimPrefix(path, "/shorts/")
		case strings.HasPrefix(path, "/embed/"):
			id = strings.TrimPrefix(path, "/embed/")
		}
	case "youtu.be":
		id = strings.TrimPrefix(path, "/")
	case "vimeo.com":
		id = strings.TrimPrefix(path, "/")
		if !vimeoIDPattern.MatchString(id) {
			return "", false
		}

		return vimeoEmbedBase + id, true
	case "player.vimeo.com":
		id = strings.TrimPrefix(path, "/video/")
		if !vimeoIDPattern.MatchString(id) {
			return "", false
		}

		return vimeoEmbedBase + id, true
	default:
		return "", false
	}
	if !youTubeIDPattern.MatchString(id) {
		return "", false
	}

	return youTubeEmbedBase + id, true
}

// ImageMIMEForExt maps a filename extension (case-insensitive) onto its MIME type.
// Exported for the storage adapter, so the supported formats stay in one table.
func ImageMIMEForExt(ext string) (string, bool) {
	mime, ok := imageMIMEByExt[strings.ToLower(ext)]

	return mime, ok
}

// uploadNamed stores image as <prefix><image.name>.<ext>, numbering the name (-2, -3, …)
// while upload reports the key taken; past MaxFileNameAttempts it is a validation error on field.
func uploadNamed(
	ctx context.Context,
	upload func(ctx context.Context, key string, body io.Reader, contentType string) (string, error),
	prefix string,
	image *coverImage,
	field string,
) (string, string, error) {
	for attempt := 1; attempt <= MaxFileNameAttempts; attempt++ {
		key := prefix + image.name + "." + image.ext
		if attempt > 1 {
			key = fmt.Sprintf("%s%s-%d.%s", prefix, image.name, attempt, image.ext)
		}

		url, err := upload(ctx, key, bytes.NewReader(image.data), image.contentType)
		if errors.Is(err, errs.ErrConflict) {
			continue
		}

		return key, url, err
	}

	return "", "", errs.NewValidationError(field, "files with this name already exist, choose another name")
}

// newArticleKey names an article-owned object under prefix: unique per upload.
func newArticleKey(prefix string, slug string, ext string) string {
	suffix := make([]byte, articleKeySuffixLen)
	_, _ = rand.Read(suffix) // crypto/rand.Read never fails; it aborts the program instead.

	return prefix + slug + "-" + hex.EncodeToString(suffix) + "." + ext
}

// ownedKey extracts the storage key of objectURL when it lies under prefix at one of baseURLs.
// Unsafe key shapes never qualify.
func ownedKey(objectURL string, prefix string, baseURLs []string) (string, bool) {
	key, ok := storageKey(objectURL, baseURLs)
	if !ok || !strings.HasPrefix(key, prefix) || strings.Contains(key, "..") {
		return "", false
	}

	return key, true
}

// isHTTPURL reports an absolute http(s) URL with a host.
func isHTTPURL(raw string) bool {
	link, err := url.Parse(raw)

	return err == nil && (link.Scheme == "http" || link.Scheme == "https") && link.Host != ""
}

// coverExt validates the cover filename and returns its lowercase extension.
func coverExt(filename string) (string, error) {
	dotIndex := strings.LastIndex(filename, ".")
	if dotIndex < 0 || dotIndex == len(filename)-1 {
		return "", errs.NewValidationError("cover", "file must have an image extension")
	}
	ext := strings.ToLower(filename[dotIndex+1:])
	if _, ok := ImageMIMEForExt(ext); !ok {
		return "", errs.NewValidationError("cover", "unsupported image type "+ext)
	}

	return ext, nil
}

// sniffVideo reports the video type of data from its leading bytes, or "" when unsupported.
func sniffVideo(data []byte) string {
	switch {
	case len(data) >= 8 && string(data[4:8]) == "ftyp":
		return mimeMP4
	case bytes.HasPrefix(data, ebmlMagic):
		return mimeWebM
	}

	return ""
}
