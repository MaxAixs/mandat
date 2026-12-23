package r2

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeAPI is a scriptable stand-in for the S3 client used by Client.
type fakeAPI struct {
	putCalls   int
	delCalls   int
	lastPut    *s3.PutObjectInput
	lastDelete *s3.DeleteObjectInput
	putErr     error
	delErr     error

	headCalls int
	getCalls  int
	copyCalls int

	lastHead *s3.HeadObjectInput
	lastGet  *s3.GetObjectInput
	lastCopy *s3.CopyObjectInput

	headOut *s3.HeadObjectOutput
	headErr error
	getBody []byte
	getErr  error
	copyErr error
}

func (f *fakeAPI) PutObject(
	ctx context.Context,
	in *s3.PutObjectInput,
	optFns ...func(*s3.Options),
) (*s3.PutObjectOutput, error) {
	f.putCalls++
	f.lastPut = in

	return &s3.PutObjectOutput{}, f.putErr
}

func (f *fakeAPI) DeleteObject(
	ctx context.Context,
	in *s3.DeleteObjectInput,
	optFns ...func(*s3.Options),
) (*s3.DeleteObjectOutput, error) {
	f.delCalls++
	f.lastDelete = in

	return &s3.DeleteObjectOutput{}, f.delErr
}

func (f *fakeAPI) HeadObject(
	ctx context.Context,
	in *s3.HeadObjectInput,
	optFns ...func(*s3.Options),
) (*s3.HeadObjectOutput, error) {
	f.headCalls++
	f.lastHead = in
	if f.headErr != nil {
		return nil, f.headErr
	}
	if f.headOut != nil {
		return f.headOut, nil
	}

	return &s3.HeadObjectOutput{}, nil
}

func (f *fakeAPI) GetObject(
	ctx context.Context,
	in *s3.GetObjectInput,
	optFns ...func(*s3.Options),
) (*s3.GetObjectOutput, error) {
	f.getCalls++
	f.lastGet = in
	if f.getErr != nil {
		return nil, f.getErr
	}

	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(f.getBody))}, nil
}

func (f *fakeAPI) CopyObject(
	ctx context.Context,
	in *s3.CopyObjectInput,
	optFns ...func(*s3.Options),
) (*s3.CopyObjectOutput, error) {
	f.copyCalls++
	f.lastCopy = in

	return &s3.CopyObjectOutput{}, f.copyErr
}

// zeroReader yields an unbounded stream of zero bytes without allocating.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)

	return len(p), nil
}

// jpegBytes returns a byte slice that net/http.DetectContentType reports as image/jpeg.
func jpegBytes() []byte {
	return append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{0}, 600)...)
}

// newTestClient builds a Client backed by the given fake API.
func newTestClient(t *testing.T, cfg Config, api *fakeAPI) *Client {
	t.Helper()

	client, err := NewClient(cfg, api)
	require.NoError(t, err, "NewClient must accept an injected API client")

	return client
}

func TestClient_Upload_RejectsSpoofedMIME(t *testing.T) {
	api := &fakeAPI{}
	client := newTestClient(t, validConfig(), api)
	body := []byte("MZ\x90\x00\x03\x00\x00\x00\x04\x00\x00\x00\xFF\xFF")

	url, err := client.Upload(context.Background(), "covers/evil.jpg", bytes.NewReader(body), "image/jpeg")

	require.Error(t, err, "an executable body must not be accepted as image/jpeg")
	assert.Empty(t, url, "no public URL may be returned for a rejected upload")
	assert.Equal(t, 0, api.putCalls, "a rejected upload must never reach object storage")
}

func TestClient_Upload_RejectsOversized(t *testing.T) {
	api := &fakeAPI{}
	client := newTestClient(t, validConfig(), api)

	// Valid JPEG prefix followed by enough zeros to exceed MaxUploadBytes.
	body := io.MultiReader(
		bytes.NewReader(jpegBytes()),
		io.LimitReader(zeroReader{}, int64(MaxUploadBytes)),
	)

	url, err := client.Upload(context.Background(), "covers/huge.jpg", body, "image/jpeg")

	require.Error(t, err, "a body larger than MaxUploadBytes must be rejected")
	assert.Empty(t, url, "no public URL may be returned for a rejected upload")
	assert.Equal(t, 0, api.putCalls, "an oversized upload must never reach object storage")
}

func TestClient_Upload_ReturnsPublicURLWithoutSecrets(t *testing.T) {
	api := &fakeAPI{}
	cfg := validConfig()
	cfg.PublicBaseURL = "https://pub.example.com/x"
	cfg.AccessKeyID = "AKID"
	cfg.SecretAccessKey = "SECRET"
	client := newTestClient(t, cfg, api)

	url, err := client.Upload(context.Background(), "covers/test.jpg", bytes.NewReader(jpegBytes()), "image/jpeg")

	require.NoError(t, err)
	assert.Equal(t, "https://pub.example.com/x/covers/test.jpg", url)
	assert.NotContains(t, url, "AKID", "the public URL must not leak the access key")
	assert.NotContains(t, url, "SECRET", "the public URL must not leak the secret key")

	require.Equal(t, 1, api.putCalls, "a successful upload must store the object exactly once")
	require.NotNil(t, api.lastPut)
	require.NotNil(t, api.lastPut.Bucket, "the upload must target a bucket")
	assert.Equal(t, cfg.Bucket, *api.lastPut.Bucket)
	require.NotNil(t, api.lastPut.Key, "the upload must use the requested key")
	assert.Equal(t, "covers/test.jpg", *api.lastPut.Key)
}

func TestClient_Delete_MissingKey_ReturnsNil(t *testing.T) {
	api := &fakeAPI{
		delErr: &smithy.GenericAPIError{Code: "NoSuchKey", Message: "missing"},
	}
	client := newTestClient(t, validConfig(), api)

	err := client.Delete(context.Background(), "covers/missing.jpg")

	require.NoError(t, err, "deleting an already absent object must be idempotent")
	assert.Equal(t, 1, api.delCalls, "Delete must issue exactly one DeleteObject call")
}

func TestClient_Upload_EmptyKeyFails(t *testing.T) {
	api := &fakeAPI{}
	client := newTestClient(t, validConfig(), api)

	url, err := client.Upload(context.Background(), "", bytes.NewReader(jpegBytes()), "image/jpeg")

	require.Error(t, err, "an empty object key must be rejected")
	assert.Empty(t, url)
	assert.Equal(t, 0, api.putCalls, "an invalid key must never reach object storage")
}

// The declared content type is not trusted: sniffing decides, so a generic
// client type must not block an otherwise valid image.
func TestClient_Upload_IgnoresDeclaredType(t *testing.T) {
	api := &fakeAPI{}
	client := newTestClient(t, validConfig(), api)

	url, err := client.Upload(
		context.Background(),
		"covers/image.jpg",
		bytes.NewReader(jpegBytes()),
		"application/octet-stream",
	)

	require.NoError(t, err, "the declared content type must be ignored")
	assert.NotEmpty(t, url)
	require.Equal(t, 1, api.putCalls, "a valid image must still be stored once")
	require.NotNil(t, api.lastPut)
	require.NotNil(t, api.lastPut.ContentType)
	assert.Equal(t, "image/jpeg", *api.lastPut.ContentType,
		"the stored content type must come from sniffing, not the caller")
}

func TestClient_Upload_RejectsExtMIMEMismatch(t *testing.T) {
	api := &fakeAPI{}
	client := newTestClient(t, validConfig(), api)

	url, err := client.Upload(
		context.Background(),
		"covers/image.png",
		bytes.NewReader(jpegBytes()),
		"image/png",
	)

	require.Error(t, err, "a JPEG body under a .png key must be rejected")
	assert.Empty(t, url)
	assert.Equal(t, 0, api.putCalls, "a mismatched extension must never reach object storage")
}

func TestClient_Upload_RejectsEmptyBody(t *testing.T) {
	api := &fakeAPI{}
	client := newTestClient(t, validConfig(), api)

	url, err := client.Upload(context.Background(), "covers/empty.jpg", bytes.NewReader(nil), "image/jpeg")

	require.Error(t, err, "an empty body is not an image")
	assert.Empty(t, url)
	assert.Equal(t, 0, api.putCalls, "an empty upload must never reach object storage")
}

func TestClient_Upload_RejectsHTML(t *testing.T) {
	api := &fakeAPI{}
	client := newTestClient(t, validConfig(), api)

	body := []byte("<!DOCTYPE html><html><body>not an image</body></html>")

	url, err := client.Upload(context.Background(), "covers/page.png", bytes.NewReader(body), "image/png")

	require.Error(t, err, "HTML claimed as image/png must be rejected")
	assert.Empty(t, url)
	assert.Equal(t, 0, api.putCalls, "non-image content must never reach object storage")
}

func TestClient_Delete_PropagatesRealErrors(t *testing.T) {
	api := &fakeAPI{
		delErr: &smithy.GenericAPIError{Code: "AccessDenied", Message: "denied"},
	}
	client := newTestClient(t, validConfig(), api)

	err := client.Delete(context.Background(), "covers/denied.jpg")

	require.Error(t, err, "a real storage failure must not be swallowed")
	assert.Equal(t, 1, api.delCalls, "Delete must issue exactly one DeleteObject call")
}

// --- Named objects: never overwritten, escaped in public URLs ---

func TestClient_Upload_NeverOverwritesAnObject(t *testing.T) {
	api := &fakeAPI{}
	client := newTestClient(t, validConfig(), api)

	_, err := client.Upload(context.Background(), "covers/test.jpg", bytes.NewReader(jpegBytes()), "image/jpeg")

	require.NoError(t, err)
	require.NotNil(t, api.lastPut.IfNoneMatch, "the put must be conditional on the key being free")
	assert.Equal(t, "*", *api.lastPut.IfNoneMatch)
}

func TestClient_Upload_ExistingKeyIsAConflict(t *testing.T) {
	for _, code := range []string{"PreconditionFailed", "ConditionalRequestConflict"} {
		t.Run(code, func(t *testing.T) {
			api := &fakeAPI{putErr: &smithy.GenericAPIError{Code: code, Message: "exists"}}
			client := newTestClient(t, validConfig(), api)

			url, err := client.Upload(context.Background(), "covers/test.jpg", bytes.NewReader(jpegBytes()), "image/jpeg")

			require.Error(t, err)
			assert.ErrorIs(t, err, errs.ErrConflict)
			assert.Empty(t, url)
		})
	}
}

func TestClient_Upload_OtherFailureIsNotAConflict(t *testing.T) {
	api := &fakeAPI{putErr: &smithy.GenericAPIError{Code: "InternalError", Message: "boom"}}
	client := newTestClient(t, validConfig(), api)

	_, err := client.Upload(context.Background(), "covers/test.jpg", bytes.NewReader(jpegBytes()), "image/jpeg")

	require.Error(t, err)
	assert.NotErrorIs(t, err, errs.ErrConflict)
}

func TestClient_Upload_EscapesANamedKeyInTheURL(t *testing.T) {
	api := &fakeAPI{}
	cfg := validConfig()
	cfg.PublicBaseURL = "https://pub.example.com/x"
	client := newTestClient(t, cfg, api)

	url, err := client.Upload(context.Background(), "images/Кіт на даху.jpg", bytes.NewReader(jpegBytes()), "image/jpeg")

	require.NoError(t, err)
	assert.Equal(t, "https://pub.example.com/x/images/%D0%9A%D1%96%D1%82%20%D0%BD%D0%B0%20%D0%B4%D0%B0%D1%85%D1%83.jpg", url)
	assert.Equal(t, "images/Кіт на даху.jpg", *api.lastPut.Key, "the object key itself stays as typed")
}

func TestClient_Copy_EscapesANamedSource(t *testing.T) {
	api := &fakeAPI{}
	cfg := validConfig()
	client := newTestClient(t, cfg, api)

	url, err := client.Copy(context.Background(), "images/Кіт на даху.jpg", "images/Кіт 2.jpg")

	require.NoError(t, err)
	assert.Equal(t, cfg.Bucket+"/images/%D0%9A%D1%96%D1%82%20%D0%BD%D0%B0%20%D0%B4%D0%B0%D1%85%D1%83.jpg", *api.lastCopy.CopySource)
	assert.True(t, strings.HasSuffix(url, "/images/%D0%9A%D1%96%D1%82%202.jpg"), url)
}

// --- Download ---

// downloadAPI embeds fakeAPI and lets a test supply the exact body reader,
// so a test can observe how much of the body Download actually consumed.
type downloadAPI struct {
	*fakeAPI
	bodyReader io.Reader
}

func (f *downloadAPI) GetObject(
	ctx context.Context,
	in *s3.GetObjectInput,
	optFns ...func(*s3.Options),
) (*s3.GetObjectOutput, error) {
	f.getCalls++
	f.lastGet = in
	if f.getErr != nil {
		return nil, f.getErr
	}
	if f.bodyReader != nil {
		return &s3.GetObjectOutput{Body: io.NopCloser(f.bodyReader)}, nil
	}

	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(f.getBody))}, nil
}

// countingReader records how many bytes the caller actually read.
type countingReader struct {
	data []byte
	read int
}

func (r *countingReader) Read(p []byte) (int, error) {
	if r.read >= len(r.data) {
		return 0, io.EOF
	}

	n := copy(p, r.data[r.read:])
	r.read += n

	return n, nil
}

func TestClient_Download_ReturnsFullBodyWithinCap(t *testing.T) {
	body := []byte("0123456789ABCDEF")
	tests := []struct {
		name     string
		maxBytes int64
	}{
		{
			name:     "smaller than cap",
			maxBytes: int64(len(body)) + 10,
		},
		{
			name:     "exactly at cap",
			maxBytes: int64(len(body)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeAPI{getBody: body}
			cfg := validConfig()
			client := newTestClient(t, cfg, api)

			data, err := client.Download(context.Background(), "pending/images/abc.webp", tt.maxBytes)

			require.NoError(t, err)
			assert.Equal(t, body, data, "Download must return the whole object")
			require.Equal(t, 1, api.getCalls, "Download must issue exactly one GetObject call")
			require.NotNil(t, api.lastGet)
			assert.Equal(t, cfg.Bucket, aws.ToString(api.lastGet.Bucket), "Download must use the configured bucket")
			assert.Equal(t, "pending/images/abc.webp", aws.ToString(api.lastGet.Key))
			assert.Nil(t, api.lastGet.Range, "Download must not send a Range header")
		})
	}
}

func TestClient_Download_RejectsBodyOverCap(t *testing.T) {
	tests := []struct {
		name     string
		body     []byte
		maxBytes int64
	}{
		{
			name:     "one byte over cap",
			body:     bytes.Repeat([]byte{0x2A}, 9),
			maxBytes: 8,
		},
		{
			name:     "far over cap",
			body:     bytes.Repeat([]byte{0x2A}, 1024),
			maxBytes: 16,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reader := &countingReader{data: tt.body}
			api := &downloadAPI{fakeAPI: &fakeAPI{}, bodyReader: reader}
			client, err := NewClient(validConfig(), api)
			require.NoError(t, err)

			data, err := client.Download(context.Background(), "pending/images/abc.webp", tt.maxBytes)

			require.Error(t, err, "a body larger than maxBytes must be rejected")
			assert.ErrorIs(t, err, errs.ErrPayloadTooLarge)
			assert.Empty(t, data, "no partial body may be returned for an oversized object")
			assert.LessOrEqual(t, reader.read, int(tt.maxBytes)+1,
				"Download must read at most maxBytes+1 bytes of the body")
			assert.Equal(t, 1, api.getCalls)
		})
	}
}

func TestClient_Download_RejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name     string
		key      string
		maxBytes int64
	}{
		{
			name:     "empty key",
			key:      "",
			maxBytes: 512,
		},
		{
			name:     "zero maxBytes",
			key:      "pending/images/abc.webp",
			maxBytes: 0,
		},
		{
			name:     "negative maxBytes",
			key:      "pending/images/abc.webp",
			maxBytes: -1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeAPI{getBody: []byte("data")}
			client := newTestClient(t, validConfig(), api)

			data, err := client.Download(context.Background(), tt.key, tt.maxBytes)

			require.Error(t, err, "invalid Download input must be rejected")
			assert.ErrorIs(t, err, errs.ErrInvalidInput)
			assert.Empty(t, data)
			assert.Equal(t, 0, api.getCalls, "invalid input must never reach object storage")
		})
	}
}

func TestClient_Download_MapsNotFoundToErrObjectNotFound(t *testing.T) {
	tests := []struct {
		name string
		code string
	}{
		{
			name: "NotFound",
			code: "NotFound",
		},
		{
			name: "NoSuchKey",
			code: "NoSuchKey",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeAPI{
				getErr: &smithy.GenericAPIError{Code: tt.code, Message: "missing"},
			}
			client := newTestClient(t, validConfig(), api)

			data, err := client.Download(context.Background(), "pending/images/missing.webp", 512)

			require.Error(t, err, "a missing object must be reported")
			assert.ErrorIs(t, err, errs.ErrObjectNotFound)
			assert.Empty(t, data)
			assert.Equal(t, 1, api.getCalls)
		})
	}
}

func TestClient_Download_WrapsOtherErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{
			name: "API error",
			err:  &smithy.GenericAPIError{Code: "AccessDenied", Message: "denied"},
		},
		{
			name: "transport error",
			err:  errors.New("get boom"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeAPI{getErr: tt.err}
			client := newTestClient(t, validConfig(), api)

			data, err := client.Download(context.Background(), "pending/images/abc.webp", 512)

			require.Error(t, err, "a storage failure must not be swallowed")
			assert.ErrorIs(t, err, tt.err, "the storage error must be wrapped, not replaced")
			assert.NotErrorIs(t, err, errs.ErrObjectNotFound, "a non-missing failure is not a missing object")
			assert.Empty(t, data)
			assert.Equal(t, 1, api.getCalls)
		})
	}
}

// --- Direct uploads: presign, inspect, copy ---

// fakePresigner is a scriptable stand-in for the S3 presign client.
type fakePresigner struct {
	calls       int
	lastIn      *s3.PutObjectInput
	lastExpires time.Duration
	url         string
	err         error
}

func (f *fakePresigner) PresignPutObject(
	ctx context.Context,
	in *s3.PutObjectInput,
	optFns ...func(*s3.PresignOptions),
) (*v4.PresignedHTTPRequest, error) {
	f.calls++
	f.lastIn = in

	var opts s3.PresignOptions
	for _, fn := range optFns {
		fn(&opts)
	}
	f.lastExpires = opts.Expires

	if f.err != nil {
		return nil, f.err
	}

	return &v4.PresignedHTTPRequest{URL: f.url}, nil
}

func newPresignTestClient(t *testing.T, api *fakeAPI, ps *fakePresigner) *Client {
	t.Helper()

	client, err := NewClient(validConfig(), api, WithPresigner(ps))
	require.NoError(t, err, "NewClient must accept a presigner option")

	return client
}

func TestClient_PresignPut_SignsBucketKeyTypeLengthAndTTL(t *testing.T) {
	api := &fakeAPI{}
	ps := &fakePresigner{url: "https://signed.example.com/upload?sig=1"}
	cfg := validConfig()
	client, err := NewClient(cfg, api, WithPresigner(ps))
	require.NoError(t, err)

	ttl := 15 * time.Minute
	url, err := client.PresignPut(context.Background(), "pending/videos/abc.mp4", "video/mp4", 12345, ttl)

	require.NoError(t, err)
	assert.Equal(t, "https://signed.example.com/upload?sig=1", url)
	require.Equal(t, 1, ps.calls, "PresignPut must presign exactly once")
	require.NotNil(t, ps.lastIn)
	require.NotNil(t, ps.lastIn.Bucket, "the presigned PUT must target a bucket")
	assert.Equal(t, cfg.Bucket, *ps.lastIn.Bucket)
	require.NotNil(t, ps.lastIn.Key, "the presigned PUT must use the requested key")
	assert.Equal(t, "pending/videos/abc.mp4", *ps.lastIn.Key)
	require.NotNil(t, ps.lastIn.ContentType, "the presigned PUT must sign the content type")
	assert.Equal(t, "video/mp4", *ps.lastIn.ContentType)
	require.NotNil(t, ps.lastIn.ContentLength, "the presigned PUT must sign the content length")
	assert.Equal(t, int64(12345), *ps.lastIn.ContentLength)
	assert.Equal(t, ttl, ps.lastExpires, "the presigned URL must expire after the requested TTL")
	assert.Equal(t, 0, api.putCalls, "presigning must not store any object")
}

func TestClient_PresignPut_RejectsInvalidInput(t *testing.T) {
	tests := []struct {
		name        string
		key         string
		contentType string
		size        int64
	}{
		{
			name:        "empty key",
			key:         "",
			contentType: "video/mp4",
			size:        1024,
		},
		{
			name:        "zero size",
			key:         "pending/videos/abc.mp4",
			contentType: "video/mp4",
			size:        0,
		},
		{
			name:        "negative size",
			key:         "pending/videos/abc.mp4",
			contentType: "video/mp4",
			size:        -1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeAPI{}
			ps := &fakePresigner{url: "https://signed.example.com/upload"}
			client := newPresignTestClient(t, api, ps)

			url, err := client.PresignPut(context.Background(), tt.key, tt.contentType, tt.size, 15*time.Minute)

			require.Error(t, err, "invalid presign input must be rejected")
			assert.ErrorIs(t, err, errs.ErrInvalidInput)
			assert.Empty(t, url, "no presigned URL may be returned for rejected input")
			assert.Equal(t, 0, ps.calls, "a rejected presign must never reach the presigner")
		})
	}
}

func TestClient_PresignPut_WithoutPresigner_ReturnsUnavailable(t *testing.T) {
	api := &fakeAPI{}
	client := newTestClient(t, validConfig(), api)

	url, err := client.PresignPut(context.Background(), "pending/videos/abc.mp4", "video/mp4", 1024, 15*time.Minute)

	require.Error(t, err, "presigning without a presigner must fail")
	assert.ErrorIs(t, err, errs.ErrServiceUnavailable)
	assert.Empty(t, url)
}

func TestClient_PresignPut_WrapsPresignerError(t *testing.T) {
	api := &fakeAPI{}
	sentinel := errors.New("presign boom")
	ps := &fakePresigner{err: sentinel}
	client := newPresignTestClient(t, api, ps)

	url, err := client.PresignPut(context.Background(), "pending/videos/abc.mp4", "video/mp4", 1024, 15*time.Minute)

	require.Error(t, err, "a presigner failure must not be swallowed")
	assert.Empty(t, url)
	assert.ErrorIs(t, err, sentinel, "the presigner error must be wrapped, not replaced")
}

func TestClient_Inspect_ReturnsSizeAndHeadBytes(t *testing.T) {
	body := []byte("0123456789ABCDEF")
	tests := []struct {
		name      string
		n         int
		wantRange string
		wantHead  []byte
	}{
		{
			name:      "prefix of a longer body",
			n:         4,
			wantRange: "bytes=0-3",
			wantHead:  []byte("0123"),
		},
		{
			name:      "first 512 bytes",
			n:         512,
			wantRange: "bytes=0-511",
			wantHead:  body,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeAPI{
				headOut: &s3.HeadObjectOutput{ContentLength: aws.Int64(int64(len(body)))},
				getBody: body,
			}
			client := newTestClient(t, validConfig(), api)

			size, head, err := client.Inspect(context.Background(), "pending/videos/abc.mp4", tt.n)

			require.NoError(t, err)
			assert.Equal(t, int64(len(body)), size, "Inspect must report the HeadObject size")
			assert.Equal(t, tt.wantHead, head)
			require.Equal(t, 1, api.headCalls, "Inspect must issue exactly one HeadObject call")
			require.NotNil(t, api.lastHead)
			assert.Equal(t, validConfig().Bucket, aws.ToString(api.lastHead.Bucket))
			assert.Equal(t, "pending/videos/abc.mp4", aws.ToString(api.lastHead.Key))
			require.Equal(t, 1, api.getCalls, "Inspect must issue exactly one ranged GetObject call")
			require.NotNil(t, api.lastGet)
			assert.Equal(t, validConfig().Bucket, aws.ToString(api.lastGet.Bucket))
			assert.Equal(t, "pending/videos/abc.mp4", aws.ToString(api.lastGet.Key))
			require.NotNil(t, api.lastGet.Range, "the GET must carry an HTTP Range header")
			assert.Equal(t, tt.wantRange, *api.lastGet.Range)
		})
	}
}

func TestClient_Inspect_TruncatesLongBodyToNBytes(t *testing.T) {
	full := bytes.Repeat([]byte{0x1A}, 1024)
	api := &fakeAPI{
		headOut: &s3.HeadObjectOutput{ContentLength: aws.Int64(int64(len(full)))},
		getBody: full,
	}
	client := newTestClient(t, validConfig(), api)

	size, head, err := client.Inspect(context.Background(), "pending/videos/abc.mp4", 512)

	require.NoError(t, err)
	assert.Equal(t, int64(1024), size, "size comes from HeadObject, not from the ranged body")
	require.Len(t, head, 512, "only the first n bytes may be returned when the body is longer")
	assert.Equal(t, full[:512], head)
	require.NotNil(t, api.lastGet.Range)
	assert.Equal(t, "bytes=0-511", *api.lastGet.Range)
}

func TestClient_Inspect_RejectsEmptyKey(t *testing.T) {
	api := &fakeAPI{}
	client := newTestClient(t, validConfig(), api)

	size, head, err := client.Inspect(context.Background(), "", 512)

	require.Error(t, err, "an empty object key must be rejected")
	assert.ErrorIs(t, err, errs.ErrInvalidInput)
	assert.Equal(t, int64(0), size)
	assert.Empty(t, head)
	assert.Equal(t, 0, api.headCalls, "an invalid key must never reach object storage")
	assert.Equal(t, 0, api.getCalls, "an invalid key must never reach object storage")
}

func TestClient_Inspect_MapsNotFoundToErrObjectNotFound(t *testing.T) {
	tests := []struct {
		name string
		code string
	}{
		{
			name: "NotFound",
			code: "NotFound",
		},
		{
			name: "NoSuchKey",
			code: "NoSuchKey",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeAPI{
				headErr: &smithy.GenericAPIError{Code: tt.code, Message: "missing"},
			}
			client := newTestClient(t, validConfig(), api)

			size, head, err := client.Inspect(context.Background(), "pending/videos/missing.mp4", 512)

			require.Error(t, err, "a missing object must be reported")
			assert.ErrorIs(t, err, errs.ErrObjectNotFound)
			assert.Equal(t, int64(0), size)
			assert.Empty(t, head)
			assert.Equal(t, 1, api.headCalls)
		})
	}
}

func TestClient_Inspect_WrapsOtherErrors(t *testing.T) {
	sentinel := &smithy.GenericAPIError{Code: "AccessDenied", Message: "denied"}
	api := &fakeAPI{headErr: sentinel}
	client := newTestClient(t, validConfig(), api)

	_, _, err := client.Inspect(context.Background(), "pending/videos/denied.mp4", 512)

	require.Error(t, err, "a real storage failure must not be swallowed")
	assert.ErrorIs(t, err, sentinel, "the storage error must be wrapped, not replaced")
	assert.NotErrorIs(t, err, errs.ErrObjectNotFound, "a permission failure is not a missing object")
}

func TestClient_Inspect_WrapsGetError(t *testing.T) {
	sentinel := errors.New("get boom")
	api := &fakeAPI{
		headOut: &s3.HeadObjectOutput{ContentLength: aws.Int64(16)},
		getErr:  sentinel,
	}
	client := newTestClient(t, validConfig(), api)

	_, _, err := client.Inspect(context.Background(), "pending/videos/abc.mp4", 512)

	require.Error(t, err, "a ranged GET failure must not be swallowed")
	assert.ErrorIs(t, err, sentinel, "the GET error must be wrapped, not replaced")
}

func TestClient_Copy_ReturnsPublicURLAndUsesBucketQualifiedSource(t *testing.T) {
	api := &fakeAPI{}
	cfg := validConfig()
	cfg.PublicBaseURL = "https://pub.example.com/x"
	client, err := NewClient(cfg, api)
	require.NoError(t, err)

	url, err := client.Copy(context.Background(), "pending/videos/abc.mp4", "videos/slug-12345678.mp4")

	require.NoError(t, err)
	assert.Equal(t, "https://pub.example.com/x/videos/slug-12345678.mp4", url)
	assert.NotContains(t, url, "AKID", "the public URL must not leak credentials")
	require.Equal(t, 1, api.copyCalls, "Copy must issue exactly one CopyObject call")
	require.NotNil(t, api.lastCopy)
	require.NotNil(t, api.lastCopy.Bucket, "the copy must target a bucket")
	assert.Equal(t, cfg.Bucket, *api.lastCopy.Bucket)
	require.NotNil(t, api.lastCopy.Key, "the copy must use the destination key")
	assert.Equal(t, "videos/slug-12345678.mp4", *api.lastCopy.Key)
	require.NotNil(t, api.lastCopy.CopySource, "the copy must reference the source object")
	assert.Equal(t, cfg.Bucket+"/pending/videos/abc.mp4", *api.lastCopy.CopySource)
}

func TestClient_Copy_RejectsEmptyKeys(t *testing.T) {
	tests := []struct {
		name string
		src  string
		dst  string
	}{
		{
			name: "empty source",
			src:  "",
			dst:  "videos/slug-12345678.mp4",
		},
		{
			name: "empty destination",
			src:  "pending/videos/abc.mp4",
			dst:  "",
		},
		{
			name: "both empty",
			src:  "",
			dst:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeAPI{}
			client := newTestClient(t, validConfig(), api)

			url, err := client.Copy(context.Background(), tt.src, tt.dst)

			require.Error(t, err, "empty copy keys must be rejected")
			assert.ErrorIs(t, err, errs.ErrInvalidInput)
			assert.Empty(t, url)
			assert.Equal(t, 0, api.copyCalls, "an invalid copy must never reach object storage")
		})
	}
}

func TestClient_Copy_MapsNotFoundToErrObjectNotFound(t *testing.T) {
	tests := []struct {
		name string
		code string
	}{
		{
			name: "NotFound",
			code: "NotFound",
		},
		{
			name: "NoSuchKey",
			code: "NoSuchKey",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeAPI{
				copyErr: &smithy.GenericAPIError{Code: tt.code, Message: "missing"},
			}
			client := newTestClient(t, validConfig(), api)

			url, err := client.Copy(context.Background(), "pending/videos/missing.mp4", "videos/slug-12345678.mp4")

			require.Error(t, err, "copying a missing source must be reported")
			assert.ErrorIs(t, err, errs.ErrObjectNotFound)
			assert.Empty(t, url)
			assert.Equal(t, 1, api.copyCalls)
		})
	}
}

func TestClient_Copy_WrapsOtherErrors(t *testing.T) {
	sentinel := errors.New("copy boom")
	api := &fakeAPI{copyErr: sentinel}
	client := newTestClient(t, validConfig(), api)

	url, err := client.Copy(context.Background(), "pending/videos/abc.mp4", "videos/slug-12345678.mp4")

	require.Error(t, err, "a real storage failure must not be swallowed")
	assert.Empty(t, url)
	assert.ErrorIs(t, err, sentinel, "the storage error must be wrapped, not replaced")
}

// TestClient_Inspect_GetSendsSingleByteRange guards the Range format for n=1.
func TestClient_Inspect_GetSendsSingleByteRange(t *testing.T) {
	api := &fakeAPI{
		headOut: &s3.HeadObjectOutput{ContentLength: aws.Int64(16)},
		getBody: []byte("0123456789ABCDEF"),
	}
	client := newTestClient(t, validConfig(), api)

	_, head, err := client.Inspect(context.Background(), "pending/videos/abc.mp4", 1)

	require.NoError(t, err)
	require.Len(t, head, 1)
	require.NotNil(t, api.lastGet.Range)
	assert.Equal(t, "bytes=0-0", *api.lastGet.Range)
}
