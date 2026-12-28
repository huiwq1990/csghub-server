//go:build !ee && !saas

package s3

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/minio/minio-go/v7"
	"opencsg.com/csghub-server/common/config"
)

type minioClient struct {
	*minio.Client
}

func NewMinio(cfg *config.Config) (Client, error) {
	mClient, err := minio.New(cfg.S3.Endpoint, clientOptions(cfg))
	if err != nil {
		return nil, fmt.Errorf("failed to init s3 client, error:%w", err)
	}
	client := &minioClient{
		Client: mClient,
	}

	return client, nil
}

// NewPublicDownloadSigner returns nil when downloads should use the primary client.
// Sign for the public host directly. Changing the host after signing invalidates SigV4.
func NewPublicDownloadSigner(cfg *config.Config) (GetObjectSigner, error) {
	endpoint := strings.TrimSpace(cfg.S3.PublicDownloadEndpoint)
	if endpoint == "" {
		return nil, nil
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || strings.ContainsAny(endpoint, "?#") {
		return nil, fmt.Errorf("invalid public S3 download endpoint: expected HTTPS host without credentials, path, query or fragment")
	}
	// A region lookup would send a request to the public endpoint during signing.
	if strings.TrimSpace(cfg.S3.Region) == "" {
		return nil, fmt.Errorf("S3 region is required for public download signing")
	}
	opts := clientOptions(cfg)
	opts.Secure = true
	client, err := minio.New(u.Host, opts)
	if err != nil {
		return nil, fmt.Errorf("initialize public S3 download signer: %w", err)
	}
	return client.PresignedGetObject, nil
}

func (c *minioClient) UploadAndValidate(ctx context.Context, bucketName, objectName string, reader io.Reader, objectSize int64) (minio.UploadInfo, error) {
	return uploadAndValidate(ctx, c.Client, bucketName, objectName, reader, objectSize)
}
