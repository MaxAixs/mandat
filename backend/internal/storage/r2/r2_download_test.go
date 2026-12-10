package r2

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
	"github.com/maxaixs/mandat/backend/internal/errs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
