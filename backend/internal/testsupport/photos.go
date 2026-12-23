package testsupport

import "github.com/maxaixs/mandat/backend/internal/models"

// Photos builds article photos from their URLs, captions and authors; missing texts are empty,
// and nil urls stay nil.
func Photos(urls []string, captions []string, authors []string) []models.Photo {
	if urls == nil {
		return nil
	}

	photos := make([]models.Photo, len(urls))
	for i, url := range urls {
		photos[i].URL = url
		if i < len(captions) {
			photos[i].Caption = captions[i]
		}
		if i < len(authors) {
			photos[i].Author = authors[i]
		}
	}

	return photos
}

// PhotoURLs lists the URLs of photos in order.
func PhotoURLs(photos []models.Photo) []string {
	urls := make([]string, 0, len(photos))
	for _, photo := range photos {
		urls = append(urls, photo.URL)
	}

	return urls
}

// PhotoCaptions lists the captions of photos in order.
func PhotoCaptions(photos []models.Photo) []string {
	captions := make([]string, 0, len(photos))
	for _, photo := range photos {
		captions = append(captions, photo.Caption)
	}

	return captions
}

// PhotoAuthors lists the authors of photos in order.
func PhotoAuthors(photos []models.Photo) []string {
	authors := make([]string, 0, len(photos))
	for _, photo := range photos {
		authors = append(authors, photo.Author)
	}

	return authors
}
