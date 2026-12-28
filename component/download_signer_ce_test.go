//go:build !ee && !saas

package component

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"opencsg.com/csghub-server/builder/git/gitserver"
	"opencsg.com/csghub-server/builder/store/database"
	"opencsg.com/csghub-server/builder/store/s3"
	"opencsg.com/csghub-server/common/types"
	"opencsg.com/csghub-server/common/utils/common"
)

func testPublicDownloadSigner(t *testing.T) s3.GetObjectSigner {
	t.Helper()
	cfg := ProvideTestConfig()
	cfg.S3.Region, cfg.S3.BucketLookup = "cn-north-1", "path"
	cfg.S3.AccessKeyID, cfg.S3.AccessKeySecret = "test-access", "test-secret"
	cfg.S3.PublicDownloadEndpoint = "public.example.invalid"
	sign, err := s3.NewPublicDownloadSigner(cfg)
	require.NoError(t, err)
	return sign
}

func checkModelDownloadURL(t *testing.T, raw, key, disposition string) {
	t.Helper()
	u, err := url.Parse(raw)
	require.NoError(t, err)
	require.Equal(t, "https", u.Scheme)
	require.Equal(t, "public.example.invalid", u.Host)
	require.Equal(t, "/test-bucket/"+key, u.Path)
	require.Equal(t, disposition, u.Query().Get("response-content-disposition"))
	require.NotEmpty(t, u.Query().Get("X-Amz-Signature"))
}

func TestModelDownloadSignerRepo(t *testing.T) {
	ctx := context.Background()
	c := initializeTestRepoComponent(ctx, t)
	c.lfsBucket = c.config.S3.Bucket
	c.publicDownloadSigner = testPublicDownloadSigner(t)
	repo := &database.Repository{ID: 123, Migrated: true}
	req := &types.GetFileReq{RepoType: types.ModelRepo, Namespace: "ns", Name: "n", Ref: "main", Lfs: true, Path: "ab/cd/ef", SaveAs: "model.gguf"}
	c.mocks.stores.RepoMock().EXPECT().FindByPath(ctx, types.ModelRepo, "ns", "n").Return(repo, nil).Times(3)
	c.mocks.stores.RepoMock().EXPECT().UpdateRepoFileDownloads(ctx, repo, mock.Anything, int64(1)).Return(nil).Once()
	key := common.BuildLfsPath(repo.ID, "abcdef", true)
	const disposition = "attachment;filename=model.gguf"
	_, _, raw, err := c.DownloadFile(ctx, req, "")
	require.NoError(t, err)
	checkModelDownloadURL(t, raw, key, disposition)

	req.Path = "model.gguf"
	c.mocks.gitServer.EXPECT().GetRepoFileContents(ctx, gitserver.GetRepoInfoByPathReq{
		RepoType: types.ModelRepo, Namespace: "ns", Name: "n", Ref: "main", Path: req.Path,
	}).Return(&types.File{LfsSHA256: "abcdef"}, nil).Twice()
	_, _, raw, err = c.SDKDownloadFile(ctx, req, "")
	require.NoError(t, err)
	checkModelDownloadURL(t, raw, key, disposition)

	internal := &url.URL{Scheme: "https", Host: "internal.example.invalid"}
	c.mocks.s3Client.EXPECT().PresignedGetObject(ctx, c.lfsBucket, key, types.OssFileExpire,
		url.Values{"response-content-disposition": {disposition}}).Return(internal, nil).Once()
	_, _, raw, err = c.InternalDownloadFile(ctx, req)
	require.NoError(t, err)
	require.Equal(t, internal.String(), raw)
}

func TestModelDownloadSignerGitLFS(t *testing.T) {
	ctx := context.Background()
	c := initializeTestGitHTTPComponent(ctx, t)
	c.publicDownloadSigner = testPublicDownloadSigner(t)
	repo := &database.Repository{ID: 123, Private: true}
	oid := strings.Repeat("ab", 32)
	key := common.BuildLfsPath(repo.ID, oid, false)
	c.mocks.stores.RepoMock().EXPECT().FindByPath(ctx, types.ModelRepo, "ns", "n").Return(repo, nil).Times(3)
	c.mocks.components.repo.EXPECT().AllowReadAccess(ctx, types.ModelRepo, "ns", "n", "user").Return(true, nil).Twice()
	c.mocks.stores.LfsMetaObjectMock().EXPECT().FindByRepoID(ctx, repo.ID).Return([]database.LfsMetaObject{{Oid: oid}}, nil).Once()
	batch, err := c.LFSBatch(ctx, types.BatchRequest{
		Operation: types.LFSBatchDownload, Namespace: "ns", Name: "n", RepoType: types.ModelRepo,
		CurrentUser: "user", Objects: []types.Pointer{{Oid: oid, Size: 100}},
	})
	require.NoError(t, err)
	require.Len(t, batch.Objects, 1)
	require.Nil(t, batch.Objects[0].Error)
	checkModelDownloadURL(t, batch.Objects[0].Actions["download"].Href, key, "")

	c.mocks.stores.LfsMetaObjectMock().EXPECT().FindByOID(ctx, repo.ID, oid).Return(nil, nil).Once()
	req := types.DownloadRequest{Oid: oid, Namespace: "ns", Name: "n", RepoType: types.ModelRepo, CurrentUser: "user", SaveAs: "model.gguf"}
	u, err := c.LfsDownload(ctx, req)
	require.NoError(t, err)
	checkModelDownloadURL(t, u.String(), key, "attachment;filename=model.gguf")

	req.CurrentUser = "denied"
	c.mocks.components.repo.EXPECT().AllowReadAccess(ctx, types.ModelRepo, "ns", "n", "denied").Return(false, nil).Once()
	u, err = c.LfsDownload(ctx, req)
	require.Error(t, err)
	require.Nil(t, u)
}

func TestModelDownloadSignerPrimary(t *testing.T) {
	internal, _ := gin.CreateTestContext(nil)
	internal.Set("X-OPENCSG-S3-Internal", true)
	for _, tc := range []struct {
		name     string
		ctx      context.Context
		repoType types.RepositoryType
	}{
		{"internal model request", internal, types.ModelRepo},
		{"dataset", context.Background(), types.DatasetRepo},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := initializeTestRepoComponent(tc.ctx, t)
			c.publicDownloadSigner = testPublicDownloadSigner(t)
			c.mocks.stores.RepoMock().EXPECT().FindByPath(tc.ctx, tc.repoType, "ns", "n").Return(&database.Repository{}, nil)
			c.mocks.gitServer.EXPECT().GetRepoFileContents(tc.ctx, mock.Anything).Return(&types.File{LfsSHA256: "abcdef"}, nil)
			c.mocks.s3Client.EXPECT().PresignedGetObject(tc.ctx, c.lfsBucket, "lfs/ab/cd/ef", types.OssFileExpire, url.Values{}).
				Return(&url.URL{Host: "internal.example.invalid", Scheme: "https"}, nil).Once()
			_, _, raw, err := c.SDKDownloadFile(tc.ctx, &types.GetFileReq{Namespace: "ns", Name: "n", RepoType: tc.repoType, Lfs: true}, "")
			require.NoError(t, err)
			require.Equal(t, "https://internal.example.invalid", raw)
		})
	}
}
