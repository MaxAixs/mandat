package models

// MediaFile is a photo kept by the server until the cloud storage takes it.
type MediaFile struct {
	Key         string
	ContentType string
	Data        []byte
}
