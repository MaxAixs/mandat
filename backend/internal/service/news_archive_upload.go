package service

// Photos sent through the server: reading and storing one, and adding one to the image archive.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/maxaixs/mandat/backend/internal/models"
)

// archiveKeyPrefix holds the photos added to the archive itself; no article owns them.
const archiveKeyPrefix = "archive/"

// archiveSaveTimeout bounds saving a stored photo, which outlives a cancelled request.
const archiveSaveTimeout = 10 * time.Second

// ArchiveUpload is a photo to add to the image archive with its optional credits.
type ArchiveUpload struct {
	File    CoverUpload
	Caption string
	Author  string
}

// AddedArchiveImage is a photo added to the archive. OnServer tells that the cloud storage is
// unavailable and the server keeps the photo for now.
type AddedArchiveImage struct {
	Image    *models.ArchiveImage
	OnServer bool
}

// AddArchiveImage converts a photo like an article one, stores it and lists it in the archive.
func (s *NewsService) AddArchiveImage(ctx context.Context, upload ArchiveUpload) (*AddedArchiveImage, error) {
	const fc = "newsService_AddArchiveImage"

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

	photo, err := s.readUploadedPhoto(upload.File)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", fc, err)
	}
	if photo, err = s.toWebP(photo, "file", ImageProcessor.FitToWebP); err != nil {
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

// readUploadedPhoto reads a photo sent through the server; its bytes tell the type, not its name.
func (s *NewsService) readUploadedPhoto(upload CoverUpload) (*coverImage, error) {
	const fc = "newsService_readUploadedPhoto"

	if s.media == nil {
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
func (s *NewsService) uploadPhoto(ctx context.Context, key string, photo *coverImage) (string, error) {
	const fc = "newsService_uploadPhoto"

	objectURL, err := s.media.Upload(ctx, key, bytes.NewReader(photo.data), photo.contentType)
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
func (s *NewsService) isOnServer(objectURL string) bool {
	_, onServer := storageKey(objectURL, []string{s.serverBase})

	return onServer
}
