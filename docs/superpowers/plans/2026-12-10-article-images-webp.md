# Article Images as WebP 1280×800 — Plan

Every photo an article stores from now on (the cover and each gallery image) is
center-cropped to 16:10, scaled to exactly 1280×800 and stored as WebP. Conversion runs
on the backend at save time; already stored images stay as they are.
Tests are written first by `test-author`, then the code.

## Decisions

- Scope: cover (`cover_url`, file upload or pasted link) and gallery `images[]`
  (pending direct upload or pasted link). Kept images (`keepURL`) and ad formats are untouched.
- Geometry: crop the largest centered 16:10 area, then scale to 1280×800 (Catmull-Rom).
  Smaller sources are upscaled, so every stored image is exactly 1280×800.
- Encoding: lossy WebP, quality 82. GIF keeps only its first frame.
- JPEG EXIF orientation is applied before cropping, so phone photos are not stored sideways.
- Inputs stay as today: jpg/png/webp/gif, ≤ 10 MB. New limit: at most 50 MP decoded
  (checked with `image.DecodeConfig` before decoding) against decompression bombs.
- A file that cannot be decoded is a 400 validation error on `cover` / `cover_url` / `images`.

## New dependencies

- `github.com/gen2brain/webp` — WebP encoder/decoder. Pure Go (libwebp compiled to WASM,
  run by wazero), so it works with `CGO_ENABLED=0` in the current Dockerfile. The standard
  library and `golang.org/x/image` can decode WebP but not encode it.
- `golang.org/x/image` — `draw.CatmullRom` for good-quality downscaling.

## Contracts

### `internal/image/imgconverter` (new)

```go
const (
	Width      = 1280
	Height     = 800
	Quality    = 82
	MaxPixels  = 50_000_000
)

var ErrUnsupportedImage = errors.New("unsupported or corrupt image") // decode failed
var ErrImageTooLarge    = errors.New("image has too many pixels")    // > MaxPixels

// ToWebP decodes data (jpeg/png/gif/webp), applies JPEG EXIF orientation,
// center-crops to Width:Height, scales to Width×Height and encodes WebP.
func ToWebP(data []byte) ([]byte, error)
```

### Service (`internal/service`)

```go
// ImageProcessor turns an accepted article photo into the stored WebP 1280×800.
// The service owns this contract; internal/image/imgconverter implements it.
type ImageProcessor interface {
	ToWebP(data []byte) ([]byte, error)
}

// MediaStorage gains:
Download(ctx context.Context, key string, maxBytes int64) ([]byte, error)
```

`NewNewsService` takes the processor; `cmd` wires an adapter over `imgconverter.ToWebP`.
Service errors map `imgconverter.ErrUnsupportedImage` / `ErrImageTooLarge` to validation errors
(no new `errResps` entries).

### R2 (`internal/storage/r2`)

`Client.Download` — `GetObject`, reads at most `maxBytes+1`, `ErrPayloadTooLarge` past the cap,
`ErrObjectNotFound` for a missing key.

## Flow changes

- `prepareCover`: after `readCover` / `fetchCover` validate the input, convert;
  `coverImage` becomes `{data: webp, ext: "webp", contentType: "image/webp"}` →
  key `covers/<slug>-<hex>.webp`.
- `prepareImages`:
  - link: `fetchImage` then convert;
  - pending: `inspectPending` (unchanged size/sniff check), then `Download` + convert into
    `item.image`; `item.pendingKey` stays so `releaseMedia` deletes the pending object after save.
  - All conversion happens before any write, as today's validation does.
- `storeImages`: `item.image` (uploaded as `images/<slug>-<hex>.webp`) is checked before
  `pendingKey`; images no longer go through `Copy` (videos still do).
- README: document the 1280×800 WebP rule and the 50 MP limit.
- Frontend: no contract change. Optional hint under the photo fields:
  «Фото буде обрізано до 1280×800 і збережено у WebP».

## Tests (test-author, RED first)

1. `internal/image/imgconverter`: generated jpeg/png/gif/webp inputs → output sniffs as WebP and decodes to
   exactly 1280×800; wide and tall sources are cropped around the center (colored bands);
   small source is upscaled; EXIF orientation 6 rotates; > 50 MP header rejected without full
   decode; garbage → `ErrUnsupportedImage`.
2. `internal/storage/r2`: `Download` happy path, cap exceeded, not found.
3. `internal/service` (fake processor + fake media): uploaded and pasted covers stored as
   `.webp` / `image/webp` with converted bytes; pending gallery images downloaded, converted,
   uploaded, never copied, pending deleted after save; link images converted; processor error
   → validation error and nothing stored; kept images untouched. Update existing tests that
   expect `Copy` for images or `.jpg/.png` keys.

## Verification

- `gofmt -l`, `go vet ./...`, `go test ./internal/image/imgconverter/ ./internal/storage/r2/ ./internal/service/`
  (service needs the SEO-WIP fakes fixed first).
- Manual: save an article with a jpg cover and a png gallery image against a local R2/MinIO,
  check both objects are `.webp`, 1280×800.
- `reviewer` agent pass, then fix findings.
