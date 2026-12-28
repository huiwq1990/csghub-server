//go:build !ee && !saas

package s3

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/stretchr/testify/require"
	"opencsg.com/csghub-server/common/config"
)

func TestPublicDownloadSigner(t *testing.T) {
	ctx := context.Background()
	const bucket, key = "model-bucket", "lfs/ab/cd/model file.gguf"
	primaryServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.URL.Path != "/"+bucket+"/"+key {
			t.Errorf("unexpected primary request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Length", "123")
		w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
		w.WriteHeader(http.StatusOK)
	}))
	defer primaryServer.Close()

	cfg := &config.Config{}
	cfg.S3.Endpoint = strings.TrimPrefix(primaryServer.URL, "http://")
	cfg.S3.AccessKeyID, cfg.S3.AccessKeySecret = "test-access", "test-secret"
	cfg.S3.Region, cfg.S3.BucketLookup = "cn-north-1", "path"
	cfg.S3.PublicDownloadEndpoint = "https://public.example.invalid/"
	sign, err := NewPublicDownloadSigner(cfg)
	require.NoError(t, err)
	require.NotNil(t, sign)
	params := url.Values{"response-content-disposition": {"attachment;filename=model.gguf"}}
	download, err := sign(ctx, bucket, key, time.Minute, params)
	require.NoError(t, err)
	require.Equal(t, "https", download.Scheme)
	require.Equal(t, "public.example.invalid", download.Host)
	require.Equal(t, "/model-bucket/lfs/ab/cd/model%20file.gguf", download.EscapedPath())
	q := download.Query()
	require.Equal(t, params.Get("response-content-disposition"), q.Get("response-content-disposition"))
	require.Equal(t, "60", q.Get("X-Amz-Expires"))
	require.Equal(t, "host", q.Get("X-Amz-SignedHeaders"))
	require.Contains(t, q.Get("X-Amz-Credential"), "/cn-north-1/s3/aws4_request")
	require.NotEmpty(t, q.Get("X-Amz-Signature"))

	primary, err := NewMinio(cfg)
	require.NoError(t, err)
	info, err := primary.StatObject(ctx, bucket, key, minio.StatObjectOptions{})
	require.NoError(t, err)
	require.Equal(t, int64(123), info.Size)
	internal, err := primary.PresignedGetObject(ctx, bucket, key, time.Minute, params)
	require.NoError(t, err)
	upload, err := primary.PresignedPutObject(ctx, bucket, key, time.Minute)
	require.NoError(t, err)
	core, err := NewMinioCore(cfg)
	require.NoError(t, err)
	part, err := core.PresignHeader(ctx, http.MethodPut, bucket, key, time.Minute, url.Values{"partNumber": {"1"}, "uploadId": {"test"}}, nil)
	require.NoError(t, err)
	for _, u := range []*url.URL{internal, upload, part} {
		require.Equal(t, primaryServer.URL, u.Scheme+"://"+u.Host)
		require.Equal(t, download.Path, u.Path)
	}
}

func TestPublicDownloadSignerConfig(t *testing.T) {
	cfg := &config.Config{}
	sign, err := NewPublicDownloadSigner(cfg)
	require.NoError(t, err)
	require.Nil(t, sign)

	cfg.S3.PublicDownloadEndpoint = "public.example.invalid:9443"
	_, err = NewPublicDownloadSigner(cfg)
	require.ErrorContains(t, err, "region")
	cfg.S3.Region = "cn-north-1"
	sign, err = NewPublicDownloadSigner(cfg)
	require.NoError(t, err)
	require.NotNil(t, sign)
	for _, endpoint := range []string{
		"http://insecure.example", "https://", "https://user:pass@example.com",
		"https://example.com/bucket", "example.com?query", "example.com#fragment",
	} {
		cfg.S3.PublicDownloadEndpoint = endpoint
		sign, err = NewPublicDownloadSigner(cfg)
		require.Error(t, err)
		require.Nil(t, sign)
	}
}
