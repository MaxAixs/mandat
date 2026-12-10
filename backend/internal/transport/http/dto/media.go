package dto

import (
	"github.com/maxaixs/mandat/backend/internal/models"
)

// VideoResponse is the video attached to an article.
type VideoResponse struct {
	Kind string `json:"kind"`
	URL  string `json:"url"`
}

// VideoToResponse maps an optional article video; nil stays nil (JSON null).
func VideoToResponse(video *models.Video) *VideoResponse {
	if video == nil {
		return nil
	}

	return &VideoResponse{Kind: string(video.Kind), URL: video.URL}
}

// ImageResponse is one article image with its optional caption and author.
type ImageResponse struct {
	URL     string `json:"url"`
	Caption string `json:"caption"`
	Author  string `json:"author"`
}

// ImagesToResponse maps the article images with their captions and authors onto a JSON
// array; none renders as [].
func ImagesToResponse(news *models.News) []ImageResponse {
	images := make([]ImageResponse, 0, len(news.ImageURLs))
	for i, url := range news.ImageURLs {
		image := ImageResponse{URL: url}
		if i < len(news.ImageCaptions) {
			image.Caption = news.ImageCaptions[i]
		}
		if i < len(news.ImageAuthors) {
			image.Author = news.ImageAuthors[i]
		}
		images = append(images, image)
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
