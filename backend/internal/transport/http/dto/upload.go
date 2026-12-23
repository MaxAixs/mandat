package dto

import (
	"time"

	"github.com/maxaixs/mandat/backend/internal/service"
)

// UploadRequest announces a video or image file the editor is about to upload.
type UploadRequest struct {
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
}

// UploadResponse is a presigned direct upload to object storage.
type UploadResponse struct {
	Key       string    `json:"key"`
	UploadURL string    `json:"upload_url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Places a photo sent through the server ends up in.
const (
	storedOnCloud  = "cloud"
	storedOnServer = "server"
)

// PendingImageResponse is a photo stored through the server. StoredOn is "server" while the
// cloud storage is unavailable, otherwise "cloud".
type PendingImageResponse struct {
	Key      string `json:"key"`
	StoredOn string `json:"stored_on"`
}

// ToInput maps the request body onto the service request.
func (r UploadRequest) ToInput() service.UploadRequest {
	return service.UploadRequest{ContentType: r.ContentType, Size: r.Size}
}

// UploadToResponse maps a presigned upload onto its response payload.
func UploadToResponse(upload *service.PresignedUpload) *UploadResponse {
	return &UploadResponse{Key: upload.Key, UploadURL: upload.UploadURL, ExpiresAt: upload.ExpiresAt}
}

// PendingImageToResponse maps a photo stored through the server onto its response payload.
func PendingImageToResponse(image *service.PendingImage) *PendingImageResponse {
	return &PendingImageResponse{Key: image.Key, StoredOn: storedOn(image.OnServer)}
}

func storedOn(onServer bool) string {
	if onServer {
		return storedOnServer
	}

	return storedOnCloud
}
