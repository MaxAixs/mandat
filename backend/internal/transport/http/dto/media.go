package dto

import (
	"github.com/maxaixs/mandat/backend/internal/models"
)

// VideoResponse is the video attached to an article, with its optional caption.
type VideoResponse struct {
	Kind    string `json:"kind"`
	URL     string `json:"url"`
	Caption string `json:"caption"`
}

// VideoToResponse maps an optional article video; nil stays nil (JSON null).
func VideoToResponse(video *models.Video) *VideoResponse {
	if video == nil {
		return nil
	}

	return &VideoResponse{Kind: string(video.Kind), URL: video.URL, Caption: video.Caption}
}

// ImageResponse is one article image with its optional caption and author.
type ImageResponse struct {
	URL     string `json:"url"`
	Caption string `json:"caption"`
	Author  string `json:"author"`
}

// ImagesToResponse maps the article photos onto a JSON array; none renders as [].
func ImagesToResponse(photos []models.Photo) []ImageResponse {
	images := make([]ImageResponse, 0, len(photos))
	for _, photo := range photos {
		images = append(images, ImageResponse(photo))
	}

	return images
}

// StringsToResponse maps a list of strings (tags, captions) onto a JSON array; none renders as [].
func StringsToResponse(values []string) []string {
	if values == nil {
		return []string{}
	}

	return values
}
