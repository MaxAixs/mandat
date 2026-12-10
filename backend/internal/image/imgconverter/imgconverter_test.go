package imgconverter_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/gen2brain/webp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/maxaixs/mandat/backend/internal/image/imgconverter"
)

var (
	red   = color.RGBA{R: 240, G: 20, B: 20, A: 255}
	green = color.RGBA{R: 20, G: 230, B: 30, A: 255}
	blue  = color.RGBA{R: 20, G: 30, B: 240, A: 255}
	black = color.RGBA{R: 10, G: 10, B: 10, A: 255}
)

type channel uint8

const (
	redChannel channel = iota
	greenChannel
	blueChannel
	darkChannel
)

func solidImage(w, h int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), &image.Uniform{C: c}, image.Point{}, draw.Src)

	return img
}

// bandedImage fills an image with consecutive color bands. When vertical is
// true, stops are x coordinates; otherwise they are y coordinates.
func bandedImage(w, h int, vertical bool, stops []int, bands []color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	start := 0

	for i, stop := range stops {
		var rect image.Rectangle
		if vertical {
			rect = image.Rect(start, 0, stop, h)
		} else {
			rect = image.Rect(0, start, w, stop)
		}

		draw.Draw(img, rect, &image.Uniform{C: bands[i]}, image.Point{}, draw.Src)
		start = stop
	}

	return img
}

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()

	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}))

	return buf.Bytes()
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()

	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))

	return buf.Bytes()
}

func encodeGIF(t *testing.T, img image.Image) []byte {
	t.Helper()

	var buf bytes.Buffer
	require.NoError(t, gif.Encode(&buf, img, nil))

	return buf.Bytes()
}

func encodeWebP(t *testing.T, img image.Image) []byte {
	t.Helper()

	var buf bytes.Buffer
	require.NoError(t, webp.Encode(&buf, img, webp.Options{Quality: 90}))

	return buf.Bytes()
}

// decodeResult asserts the WebP container and the exact output geometry.
func decodeResult(t *testing.T, data []byte) image.Image {
	t.Helper()

	require.GreaterOrEqual(t, len(data), 12)
	require.True(t, bytes.HasPrefix(data, []byte("RIFF")), "output must start with RIFF")
	require.Equal(t, []byte("WEBP"), data[8:12], "output must carry the WEBP fourcc")

	img, err := webp.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	require.Equal(t, imgconverter.Width, img.Bounds().Dx())
	require.Equal(t, imgconverter.Height, img.Bounds().Dy())

	return img
}

// assertDominant uses a channel margin instead of exact colors: lossy WebP
// shifts RGB values, but a solid band keeps its dominant channel.
func assertDominant(t *testing.T, img image.Image, x, y int, want channel) {
	t.Helper()

	r, g, b, _ := img.At(x, y).RGBA()
	rr, gg, bb := int(r>>8), int(g>>8), int(b>>8)

	switch want {
	case redChannel:
		assert.Greater(t, rr, gg+30, "red band at (%d,%d): R=%d G=%d B=%d", x, y, rr, gg, bb)
		assert.Greater(t, rr, bb+30, "red band at (%d,%d): R=%d G=%d B=%d", x, y, rr, gg, bb)
	case greenChannel:
		assert.Greater(t, gg, rr+30, "green band at (%d,%d): R=%d G=%d B=%d", x, y, rr, gg, bb)
		assert.Greater(t, gg, bb+30, "green band at (%d,%d): R=%d G=%d B=%d", x, y, rr, gg, bb)
	case blueChannel:
		assert.Greater(t, bb, rr+30, "blue band at (%d,%d): R=%d G=%d B=%d", x, y, rr, gg, bb)
		assert.Greater(t, bb, gg+30, "blue band at (%d,%d): R=%d G=%d B=%d", x, y, rr, gg, bb)
	case darkChannel:
		assert.Less(t, rr+gg+bb, 120, "dark band at (%d,%d): R=%d G=%d B=%d", x, y, rr, gg, bb)
	}
}

// insertExifOrientation adds an APP1 Exif segment with a little-endian TIFF
// header and a single Orientation (0x0112) entry directly after the SOI.
func insertExifOrientation(t *testing.T, jpegData []byte, orientation uint16) []byte {
	t.Helper()

	require.True(t, bytes.HasPrefix(jpegData, []byte{0xff, 0xd8}), "expected JPEG SOI")

	payload := new(bytes.Buffer)
	payload.WriteString("Exif\x00\x00")
	payload.WriteString("II") // little-endian TIFF
	require.NoError(t, binary.Write(payload, binary.LittleEndian, uint16(42)))
	require.NoError(t, binary.Write(payload, binary.LittleEndian, uint32(8))) // IFD0 offset
	require.NoError(t, binary.Write(payload, binary.LittleEndian, uint16(1))) // one entry
	require.NoError(t, binary.Write(payload, binary.LittleEndian, uint16(0x0112)))
	require.NoError(t, binary.Write(payload, binary.LittleEndian, uint16(3))) // SHORT
	require.NoError(t, binary.Write(payload, binary.LittleEndian, uint32(1))) // count
	require.NoError(t, binary.Write(payload, binary.LittleEndian, orientation))
	payload.Write([]byte{0, 0})                                               // pad the 4-byte value field
	require.NoError(t, binary.Write(payload, binary.LittleEndian, uint32(0))) // no next IFD

	segment := new(bytes.Buffer)
	segment.Write([]byte{0xff, 0xe1}) // APP1
	require.NoError(t, binary.Write(segment, binary.BigEndian, uint16(payload.Len()+2)))
	segment.Write(payload.Bytes())

	out := make([]byte, 0, len(jpegData)+segment.Len())
	out = append(out, jpegData[:2]...)
	out = append(out, segment.Bytes()...)
	out = append(out, jpegData[2:]...)

	return out
}

// pngHeaderOnly emits a valid signature and IHDR with no pixel data: a full
// decode of these bytes fails, so accepting them proves the header was enough.
func pngHeaderOnly(t *testing.T, w, h uint32) []byte {
	t.Helper()

	var out bytes.Buffer
	out.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})

	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], w)
	binary.BigEndian.PutUint32(ihdr[4:8], h)
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // truecolor
	// Compression, filter and interlace are zero.

	chunk := append([]byte("IHDR"), ihdr...)

	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(ihdr)))
	out.Write(length[:])
	out.Write(chunk)

	var checksum [4]byte
	binary.BigEndian.PutUint32(checksum[:], crc32.ChecksumIEEE(chunk))
	out.Write(checksum[:])

	return out.Bytes()
}

func TestToWebP_SupportedFormats(t *testing.T) {
	src := solidImage(640, 400, color.RGBA{R: 30, G: 90, B: 200, A: 255})

	tests := []struct {
		name   string
		encode func(*testing.T, image.Image) []byte
	}{
		{name: "jpeg", encode: encodeJPEG},
		{name: "png", encode: encodePNG},
		{name: "gif", encode: encodeGIF},
		{name: "webp", encode: encodeWebP},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := imgconverter.ToWebP(tt.encode(t, src))

			require.NoError(t, err)
			decodeResult(t, out)
		})
	}
}

func TestToWebP_CenterCrop(t *testing.T) {
	t.Run("wide source keeps only the centered area", func(t *testing.T) {
		// A 3200x1000 source crops to 1600x1000 (x 800..2400). The middle
		// band is deliberately wider than that window so all four output
		// edges must still be green after cropping.
		src := bandedImage(3200, 1000, true, []int{700, 2500, 3200}, []color.RGBA{red, green, blue})

		out, err := imgconverter.ToWebP(encodePNG(t, src))
		require.NoError(t, err)

		img := decodeResult(t, out)
		assertDominant(t, img, imgconverter.Width/2, imgconverter.Height/2, greenChannel)
		assertDominant(t, img, 16, imgconverter.Height/2, greenChannel)
		assertDominant(t, img, imgconverter.Width-17, imgconverter.Height/2, greenChannel)
	})

	t.Run("tall source keeps only the centered area", func(t *testing.T) {
		// A 1000x3200 source crops to 1000x625 (y 1288..1913), entirely
		// inside the middle band.
		src := bandedImage(1000, 3200, false, []int{1100, 2100, 3200}, []color.RGBA{red, green, blue})

		out, err := imgconverter.ToWebP(encodePNG(t, src))
		require.NoError(t, err)

		img := decodeResult(t, out)
		assertDominant(t, img, imgconverter.Width/2, imgconverter.Height/2, greenChannel)
		assertDominant(t, img, imgconverter.Width/2, 16, greenChannel)
		assertDominant(t, img, imgconverter.Width/2, imgconverter.Height-17, greenChannel)
	})
}

func TestToWebP_UpscalesSmallSource(t *testing.T) {
	src := solidImage(160, 100, color.RGBA{R: 180, G: 40, B: 90, A: 255})

	out, err := imgconverter.ToWebP(encodePNG(t, src))
	require.NoError(t, err)

	img := decodeResult(t, out)
	assertDominant(t, img, imgconverter.Width/2, imgconverter.Height/2, redChannel)
}

// quadrantImage paints the four quadrants red (top-left), green (top-right),
// blue (bottom-left) and black (bottom-right).
func quadrantImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	quadrants := []struct {
		rect image.Rectangle
		c    color.RGBA
	}{
		{image.Rect(0, 0, w/2, h/2), red},
		{image.Rect(w/2, 0, w, h/2), green},
		{image.Rect(0, h/2, w/2, h), blue},
		{image.Rect(w/2, h/2, w, h), black},
	}
	for _, q := range quadrants {
		draw.Draw(img, q.rect, &image.Uniform{C: q.c}, image.Point{}, draw.Src)
	}

	return img
}

// assertQuadrants checks the dominant color at the center of each output quadrant,
// listed as top-left, top-right, bottom-left, bottom-right.
func assertQuadrants(t *testing.T, img image.Image, want [4]channel) {
	t.Helper()

	points := [4]image.Point{
		{imgconverter.Width / 4, imgconverter.Height / 4},
		{imgconverter.Width * 3 / 4, imgconverter.Height / 4},
		{imgconverter.Width / 4, imgconverter.Height * 3 / 4},
		{imgconverter.Width * 3 / 4, imgconverter.Height * 3 / 4},
	}
	for i, p := range points {
		assertDominant(t, img, p.X, p.Y, want[i])
	}
}

func TestToWebP_JPEGEXIFOrientation(t *testing.T) {
	// The expected layouts follow the EXIF spec: 2 mirror, 3 rotate 180, 4 flip,
	// 5 mirror + rotate 270 CW, 6 rotate 90 CW, 7 mirror + rotate 90 CW, 8 rotate 270 CW.
	// Sources are sized so the oriented image is exactly 16:10 and nothing is cropped.
	landscape := encodeJPEG(t, quadrantImage(1600, 1000))
	portrait := encodeJPEG(t, quadrantImage(1000, 1600))

	tests := []struct {
		name        string
		source      []byte
		orientation uint16 // zero means no EXIF segment
		want        [4]channel
	}{
		{"no exif", landscape, 0, [4]channel{redChannel, greenChannel, blueChannel, darkChannel}},
		{"1 keeps the source", landscape, 1, [4]channel{redChannel, greenChannel, blueChannel, darkChannel}},
		{"2 mirrors horizontally", landscape, 2, [4]channel{greenChannel, redChannel, darkChannel, blueChannel}},
		{"3 rotates 180", landscape, 3, [4]channel{darkChannel, blueChannel, greenChannel, redChannel}},
		{"4 flips vertically", landscape, 4, [4]channel{blueChannel, darkChannel, redChannel, greenChannel}},
		{"5 transposes", portrait, 5, [4]channel{redChannel, blueChannel, greenChannel, darkChannel}},
		{"6 rotates 90 CW", portrait, 6, [4]channel{blueChannel, redChannel, darkChannel, greenChannel}},
		{"7 transverses", portrait, 7, [4]channel{darkChannel, greenChannel, blueChannel, redChannel}},
		{"8 rotates 270 CW", portrait, 8, [4]channel{greenChannel, darkChannel, redChannel, blueChannel}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := tt.source
			if tt.orientation != 0 {
				data = insertExifOrientation(t, data, tt.orientation)
			}

			out, err := imgconverter.ToWebP(data)

			require.NoError(t, err)
			assertQuadrants(t, decodeResult(t, out), tt.want)
		})
	}
}

func TestToWebP_JPEGEXIFOrientationAfterFillBytes(t *testing.T) {
	// JPEG allows any number of 0xFF fill bytes before a marker.
	withExif := insertExifOrientation(t, encodeJPEG(t, quadrantImage(1000, 1600)), 6)

	for _, fill := range []int{1, 3} {
		t.Run(fmt.Sprintf("%d fill bytes", fill), func(t *testing.T) {
			data := append([]byte{}, withExif[:2]...)
			data = append(data, bytes.Repeat([]byte{0xFF}, fill)...)
			data = append(data, withExif[2:]...)

			out, err := imgconverter.ToWebP(data)

			require.NoError(t, err)
			assertQuadrants(t, decodeResult(t, out), [4]channel{blueChannel, redChannel, darkChannel, greenChannel})
		})
	}
}

func TestToWebP_RejectsOversizedImage(t *testing.T) {
	// 10000x10000 is 100 MP, above imgconverter.MaxPixels. These bytes contain
	// only IHDR, so a full pixel decode would fail differently.
	out, err := imgconverter.ToWebP(pngHeaderOnly(t, 10000, 10000))

	assert.ErrorIs(t, err, imgconverter.ErrImageTooLarge)
	assert.Empty(t, out)
}

func TestToWebP_RejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{name: "empty input", data: nil},
		{name: "garbage bytes", data: []byte("this is not an image at all")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := imgconverter.ToWebP(tt.data)

			assert.ErrorIs(t, err, imgconverter.ErrUnsupportedImage)
			assert.Empty(t, out)
		})
	}
}

func TestToWebP_StoredSizeWebPPassesThrough(t *testing.T) {
	// A photo already stored by the site (WebP 1280x800) is copied, not re-compressed.
	stored := encodeWebP(t, solidImage(imgconverter.Width, imgconverter.Height, red))

	out, err := imgconverter.ToWebP(stored)

	require.NoError(t, err)
	assert.Equal(t, stored, out)
}

func TestToWebP_OtherWebPIsConverted(t *testing.T) {
	webpOfOtherSize := encodeWebP(t, solidImage(640, 400, red))

	out, err := imgconverter.ToWebP(webpOfOtherSize)

	require.NoError(t, err)
	assert.NotEqual(t, webpOfOtherSize, out)
	decodeResult(t, out)
}
