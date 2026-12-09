package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestImageMIMEForExt_MapsSupportedExtensions pins the case-insensitive extension
// table and that unsupported or empty extensions are rejected.
func TestImageMIMEForExt_MapsSupportedExtensions(t *testing.T) {
	tests := []struct {
		name string
		ext  string
		want string
		ok   bool
	}{
		{name: "jpg", ext: "jpg", want: "image/jpeg", ok: true},
		{name: "uppercase JPG", ext: "JPG", want: "image/jpeg", ok: true},
		{name: "jpeg", ext: "jpeg", want: "image/jpeg", ok: true},
		{name: "mixed case Jpeg", ext: "Jpeg", want: "image/jpeg", ok: true},
		{name: "png", ext: "png", want: "image/png", ok: true},
		{name: "uppercase PNG", ext: "PNG", want: "image/png", ok: true},
		{name: "webp", ext: "webp", want: "image/webp", ok: true},
		{name: "uppercase WEBP", ext: "WEBP", want: "image/webp", ok: true},
		{name: "gif", ext: "gif", want: "image/gif", ok: true},
		{name: "uppercase GIF", ext: "GIF", want: "image/gif", ok: true},
		{name: "svg unsupported", ext: "svg", ok: false},
		{name: "bmp unsupported", ext: "bmp", ok: false},
		{name: "empty unsupported", ext: "", ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ImageMIMEForExt(tt.ext)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestImageExtForMIME_MapsSupportedTypes pins the reverse table from sniffed MIME
// onto the canonical key extension, and that non-image types are rejected.
func TestImageExtForMIME_MapsSupportedTypes(t *testing.T) {
	tests := []struct {
		name string
		mime string
		want string
		ok   bool
	}{
		{name: "jpeg", mime: "image/jpeg", want: "jpg", ok: true},
		{name: "png", mime: "image/png", want: "png", ok: true},
		{name: "webp", mime: "image/webp", want: "webp", ok: true},
		{name: "gif", mime: "image/gif", want: "gif", ok: true},
		{name: "svg unsupported", mime: "image/svg+xml", ok: false},
		{name: "plain text unsupported", mime: "text/plain", ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := imageExtForMIME(tt.mime)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}
