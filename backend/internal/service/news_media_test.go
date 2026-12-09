package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestSniffVideo_DetectsSupportedVideoTypes pins that ISO BMFF bytes (ftyp at
// offset 4) map onto video/mp4, EBML magic maps onto video/webm, and that
// images, text, empty and truncated inputs are not mistaken for video.
func TestSniffVideo_DetectsSupportedVideoTypes(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		want string
	}{
		{
			name: "mp4 isom",
			data: []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x00, 0x00},
			want: "video/mp4",
		},
		{
			name: "mp4 mp42",
			data: []byte{0x00, 0x00, 0x00, 0x20, 'f', 't', 'y', 'p', 'm', 'p', '4', '2', 0x00, 0x00, 0x00, 0x00},
			want: "video/mp4",
		},
		{
			name: "webm",
			data: []byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F, 0x42, 0x86, 0x81, 0x01, 0x42, 0xF7, 0x81, 0x01},
			want: "video/webm",
		},
		{
			name: "png is not video",
			data: []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D},
			want: "",
		},
		{
			name: "jpeg is not video",
			data: []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01},
			want: "",
		},
		{
			name: "plain text is not video",
			data: []byte("just some plain text, not a video at all"),
			want: "",
		},
		{
			name: "empty input",
			data: []byte{},
			want: "",
		},
		{
			name: "nil input",
			data: nil,
			want: "",
		},
		{
			name: "shorter than ftyp window",
			data: []byte{0x00, 0x00, 0x00},
			want: "",
		},
		{
			name: "shorter than ebml magic",
			data: []byte{0x1A, 0x45, 0xDF},
			want: "",
		},
		{
			name: "short text",
			data: []byte("short"),
			want: "",
		},
		{
			name: "seven bytes are not enough",
			data: []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y'},
			want: "",
		},
		{
			name: "ftyp at offset zero is not mp4",
			data: []byte{'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x00, 0x00},
			want: "",
		},
		{
			name: "ftyp at offset five is not mp4",
			data: []byte{0x00, 0x00, 0x00, 0x00, 0x00, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, sniffVideo(tt.data))
		})
	}
}
