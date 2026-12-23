// Package imgconverter turns photos into the stored WebP: covers cropped to Width×Height,
// article photos whole, within FitWidth×FitHeight.
package imgconverter

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // register GIF decoding
	_ "image/jpeg" // register JPEG decoding
	_ "image/png"  // register PNG decoding

	"github.com/gen2brain/webp" // registers WebP decoding and encodes WebP
	"golang.org/x/image/draw"
)

// Output size of a cover, the largest size of an article photo, the quality of both and the
// largest accepted source.
const (
	Width     = 1280
	Height    = 800
	FitWidth  = 1280
	FitHeight = 1600
	Quality   = 82
	MaxPixels = 50_000_000
	// MaxSide keeps the memory for scaling a very long image in bounds.
	MaxSide = 20_000
)

var (
	// ErrUnsupportedImage marks input that is not a decodable jpeg, png, gif or webp image.
	ErrUnsupportedImage = errors.New("unsupported or corrupt image")
	// ErrImageTooLarge marks a source with more than MaxPixels pixels or a side over MaxSide.
	ErrImageTooLarge = errors.New("image has too many pixels")
)

// EXIF orientation values (tag 0x0112); 5–8 swap width and height.
const (
	orientNormal     = 1
	orientFlipH      = 2
	orientRotate180  = 3
	orientFlipV      = 4
	orientTranspose  = 5
	orientRotate90   = 6
	orientTransverse = 7
	orientRotate270  = 8
)

// Converter offers the conversions to callers that depend on an interface.
type Converter struct{}

// ToWebP converts data with the package-level ToWebP.
func (Converter) ToWebP(data []byte) ([]byte, error) {
	return ToWebP(data)
}

// FitToWebP converts data with the package-level FitToWebP.
func (Converter) FitToWebP(data []byte) ([]byte, error) {
	return FitToWebP(data)
}

// ToWebP decodes data, applies JPEG EXIF orientation, crops the largest centered
// Width:Height area, scales it to exactly Width×Height and encodes it as WebP.
func ToWebP(data []byte) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupportedImage, err)
	}
	// A cover the site already stored is copied as is: encoding it again only loses quality.
	if format == "webp" && cfg.Width == Width && cfg.Height == Height {
		return bytes.Clone(data), nil
	}

	src, _, orientation, err := decode(data)
	if err != nil {
		return nil, err
	}

	// The crop is centered, so it stays centered under any EXIF transform: scale the
	// matching source area first and orient only the small result.
	swap := orientation >= orientTranspose
	scaledW, scaledH := Width, Height
	if swap {
		scaledW, scaledH = Height, Width
	}

	return encode(src, centerCrop(src.Bounds(), scaledW, scaledH), scaledW, scaledH, orientation)
}

// FitToWebP decodes data, applies JPEG EXIF orientation, scales the whole image down to fit
// FitWidth×FitHeight and encodes it as WebP. A smaller image keeps its size.
func FitToWebP(data []byte) ([]byte, error) {
	src, format, orientation, err := decode(data)
	if err != nil {
		return nil, err
	}

	srcW, srcH := src.Bounds().Dx(), src.Bounds().Dy()
	limitW, limitH := FitWidth, FitHeight
	if orientation >= orientTranspose {
		limitW, limitH = FitHeight, FitWidth
	}
	fits := srcW <= limitW && srcH <= limitH
	// A photo the site already stored is copied as is; one with metadata or animation is not.
	if format == "webp" && fits && (bytes.Equal(data[12:16], []byte("VP8 ")) || bytes.Equal(data[12:16], []byte("VP8L"))) {
		return bytes.Clone(data), nil
	}

	scaledW, scaledH := srcW, srcH
	switch {
	case fits:
	case srcW*limitH > srcH*limitW:
		scaledW, scaledH = limitW, max((srcH*limitW+srcW/2)/srcW, 1)
	default:
		scaledW, scaledH = max((srcW*limitH+srcH/2)/srcH, 1), limitH
	}

	return encode(src, src.Bounds(), scaledW, scaledH, orientation)
}

// decode reads an accepted image with its format and EXIF orientation.
func decode(data []byte) (image.Image, string, int, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, "", 0, fmt.Errorf("%w: %w", ErrUnsupportedImage, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, "", 0, fmt.Errorf("%w: empty %dx%d image", ErrUnsupportedImage, cfg.Width, cfg.Height)
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxPixels || max(cfg.Width, cfg.Height) > MaxSide {
		return nil, "", 0, fmt.Errorf("%w: %dx%d", ErrImageTooLarge, cfg.Width, cfg.Height)
	}

	src, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, "", 0, fmt.Errorf("%w: %w", ErrUnsupportedImage, err)
	}
	orientation := orientNormal
	if format == "jpeg" {
		orientation = jpegOrientation(data)
	}

	return src, format, orientation, nil
}

// encode scales area of src to w×h, applies the EXIF orientation and encodes the result as WebP.
func encode(src image.Image, area image.Rectangle, w, h, orientation int) ([]byte, error) {
	scaled := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), src, area, draw.Src, nil)

	var buf bytes.Buffer
	options := webp.Options{Quality: Quality, Method: webp.DefaultMethod}
	if err := webp.Encode(&buf, orient(scaled, orientation), options); err != nil {
		return nil, fmt.Errorf("encode webp: %w", err)
	}

	return buf.Bytes(), nil
}

// jpegOrientation reads the EXIF orientation of a JPEG; 1 when absent or malformed.
func jpegOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return orientNormal
	}

	for pos := 2; pos+4 <= len(data); {
		if data[pos] != 0xFF {
			return orientNormal
		}
		// Any number of 0xFF fill bytes may precede a marker code.
		for pos+4 < len(data) && data[pos+1] == 0xFF {
			pos++
		}
		marker := data[pos+1]
		if marker == 0xD8 || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			pos += 2

			continue
		}
		if marker == 0xDA || marker == 0xD9 { // image data or end: no EXIF before it
			return orientNormal
		}

		size := int(binary.BigEndian.Uint16(data[pos+2:]))
		end := pos + 2 + size
		if size < 2 || end > len(data) {
			return orientNormal
		}
		segment := data[pos+4 : end]
		if marker == 0xE1 && bytes.HasPrefix(segment, []byte("Exif\x00\x00")) {
			return tiffOrientation(segment[6:])
		}
		pos = end
	}

	return orientNormal
}

// tiffOrientation finds tag 0x0112 in IFD0 of an EXIF TIFF block; 1 when absent.
func tiffOrientation(tiff []byte) int {
	const (
		orientationTag = 0x0112
		entrySize      = 12
	)

	if len(tiff) < 8 {
		return orientNormal
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return orientNormal
	}

	ifd := int(order.Uint32(tiff[4:]))
	if ifd < 8 || ifd+2 > len(tiff) {
		return orientNormal
	}
	count := int(order.Uint16(tiff[ifd:]))
	for i := range count {
		entry := ifd + 2 + i*entrySize
		if entry+entrySize > len(tiff) {
			return orientNormal
		}
		if order.Uint16(tiff[entry:]) != orientationTag {
			continue
		}
		value := int(order.Uint16(tiff[entry+8:]))
		if value < orientNormal || value > orientRotate270 {
			return orientNormal
		}

		return value
	}

	return orientNormal
}

// centerCrop returns the largest rectangle of ratio w:h centered in bounds.
func centerCrop(bounds image.Rectangle, w, h int) image.Rectangle {
	srcW, srcH := bounds.Dx(), bounds.Dy()
	cropW, cropH := srcW, srcW*h/w
	if cropH > srcH {
		cropW, cropH = srcH*w/h, srcH
	}
	cropW, cropH = max(cropW, 1), max(cropH, 1)

	x0 := bounds.Min.X + (srcW-cropW)/2
	y0 := bounds.Min.Y + (srcH-cropH)/2

	return image.Rect(x0, y0, x0+cropW, y0+cropH)
}

// orient applies an EXIF orientation to img; 1 and unknown values return it unchanged.
func orient(img *image.NRGBA, orientation int) *image.NRGBA {
	if orientation <= orientNormal || orientation > orientRotate270 {
		return img
	}

	w, h := img.Rect.Dx(), img.Rect.Dy()
	dstW, dstH := w, h
	if orientation >= orientTranspose {
		dstW, dstH = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))

	for y := range dstH {
		for x := range dstW {
			sx, sy := sourcePoint(orientation, x, y, w, h)
			si := img.PixOffset(sx, sy)
			di := dst.PixOffset(x, y)
			copy(dst.Pix[di:di+4], img.Pix[si:si+4])
		}
	}

	return dst
}

// sourcePoint maps the oriented pixel (x, y) back onto the w×h source.
func sourcePoint(orientation, x, y, w, h int) (int, int) {
	switch orientation {
	case orientFlipH:
		return w - 1 - x, y
	case orientRotate180:
		return w - 1 - x, h - 1 - y
	case orientFlipV:
		return x, h - 1 - y
	case orientTranspose:
		return y, x
	case orientRotate90:
		return y, h - 1 - x
	case orientTransverse:
		return w - 1 - y, h - 1 - x
	case orientRotate270:
		return w - 1 - y, x
	default:
		return x, y
	}
}
