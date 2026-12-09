package service

import "strings"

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

// imageExtForMIME maps a sniffed MIME type onto the canonical key extension.
func imageExtForMIME(mime string) (string, bool) {
	ext, ok := imageExtByMIME[mime]

	return ext, ok
}

// ImageMIMEForExt maps a filename extension (case-insensitive) onto its MIME type.
// Exported for the storage adapter, so the supported formats stay in one table.
func ImageMIMEForExt(ext string) (string, bool) {
	mime, ok := imageMIMEByExt[strings.ToLower(ext)]

	return mime, ok
}
