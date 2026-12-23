package models

import "time"

// Media are the photos and the video of an article.
type Media struct {
	// Cover has an empty URL when the article has no cover.
	Cover Photo
	// Images are the extra photos in display order.
	Images []Photo
	// Video is nil when the article has no video.
	Video *Video
}

// Photo is one picture with its optional caption and author.
type Photo struct {
	URL     string
	Caption string
	Author  string
}

// VideoKind tells how an article video is delivered.
type VideoKind string

const (
	// VideoKindFile is a file stored in our object storage.
	VideoKindFile VideoKind = "file"
	// VideoKindEmbed is a canonical YouTube or Vimeo player URL.
	VideoKindEmbed VideoKind = "embed"
)

// Valid reports whether k is a known video kind.
func (k VideoKind) Valid() bool {
	return k == VideoKindFile || k == VideoKindEmbed
}

// Video is the single video attached to an article.
type Video struct {
	Kind VideoKind
	URL  string
	// Caption is the optional text under the video.
	Caption string
}

// ArchiveKind tells where an archive photo comes from.
type ArchiveKind string

// Archive photo kinds.
const (
	ArchiveKindCover ArchiveKind = "cover"
	ArchiveKindImage ArchiveKind = "image"
	// ArchiveKindUpload is a photo added to the archive itself.
	ArchiveKindUpload ArchiveKind = "upload"
)

// ArchiveImage is one photo kept in the storage, with the article that uses it. A photo added to
// the archive itself has no article, and NewsCreatedAt is the time it was added.
type ArchiveImage struct {
	URL           string
	Kind          ArchiveKind
	Caption       string
	Author        string
	NewsSlug      string
	NewsTitle     string
	NewsCreatedAt time.Time
}
