package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloud.google.com/go/storage"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/container"
	"github.com/aws/aws-sdk-go-v2/aws"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"
	"google.golang.org/api/option"

	"github.com/weaveplatform/spaceweave/internal/app/config"
	"github.com/weaveplatform/spaceweave/internal/platform/blob"
	"github.com/weaveplatform/spaceweave/internal/platform/blob/azure"
	"github.com/weaveplatform/spaceweave/internal/platform/blob/s3"
	"github.com/weaveplatform/spaceweave/pkg/containertest"
)

func TestUnitOpenBlobStoreOnDisk(t *testing.T) {
	root := filepath.Join(t.TempDir(), "blobs")
	st, info, err := OpenBlobStore(t.Context(), config.Blob{Backend: "fs", FS: config.BlobFS{Root: root}})
	if err != nil {
		t.Fatal(err)
	}
	if info != (Storage{Backend: "fs"}) {
		t.Fatalf("%+v", info)
	}
	if ok, err := st.Exists(t.Context(), emptySHA256); err != nil || !ok {
		t.Fatalf("the probe must leave the empty blob: %v %v", ok, err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("the root was not created: %v", err)
	}
}

func TestUnitOpenBlobStoreRefusesWhatItCannotBuild(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]config.Blob{
		"unknown backend": {Backend: "tape"},
		"fs under a file": {Backend: "fs", FS: config.BlobFS{Root: filepath.Join(file, "blobs")}},
		"azure bad connection string": {Backend: "azure", Azure: config.BlobAzure{
			Container: "c", ConnectionString: "not a connection string",
		}},
	}
	for name, b := range cases {
		if _, _, err := OpenBlobStore(t.Context(), b); !errors.Is(err, ErrBlobStore) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A store that builds but does not answer fails start-up, naming where it
// looked, rather than failing the first upload.
func TestUnitOpenBlobStoreProbesTheStore(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("AWS_MAX_ATTEMPTS", "1")
	_, _, err := OpenBlobStore(t.Context(), config.Blob{Backend: "s3", S3: config.BlobS3{
		Bucket: "plans", Endpoint: "http://127.0.0.1:1", Region: "eu-west-2", PathStyle: true,
	}})
	if !errors.Is(err, ErrBlobStore) || !strings.Contains(err.Error(), "s3://plans does not answer") {
		t.Fatalf("%v", err)
	}
}

func TestUnitAzureClientCredentials(t *testing.T) {
	base := config.BlobAzure{Account: "acct", Container: "c"}
	with := func(f func(*config.BlobAzure)) config.BlobAzure { a := base; f(&a); return a }
	cases := map[string]struct {
		in    config.BlobAzure
		check func(t *testing.T, got azure.ClientConfig)
	}{
		"connection string": {
			with(func(a *config.BlobAzure) { a.ConnectionString = "cs" }),
			func(t *testing.T, got azure.ClientConfig) { want(t, got.ConnectionString, "cs") },
		},
		"shared key": {
			with(func(a *config.BlobAzure) { a.AccountKey = "k" }),
			func(t *testing.T, got azure.ClientConfig) { want(t, got.AccountKey, "k") },
		},
		"sas": {
			with(func(a *config.BlobAzure) { a.SASToken = "sv=1" }),
			func(t *testing.T, got azure.ClientConfig) { want(t, got.SASToken, "sv=1") },
		},
		"managed identity": {with(func(a *config.BlobAzure) {
			a.Credential, a.ManagedIdentityClientID = config.AzureManagedIdentity, "id"
		}), func(t *testing.T, got azure.ClientConfig) { want(t, got.ManagedIdentityClientID, "id") }},
		"default": {base, func(t *testing.T, got azure.ClientConfig) {
			if got.Credential != nil || got.AccountKey != "" {
				t.Errorf("default must leave the SDK's chain to choose: %+v", got)
			}
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cc, err := azureClient(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			want(t, cc.Account, "acct")
			want(t, cc.Container, "c")
			tc.check(t, cc)
		})
	}
	// Without the federated token the pod was meant to have, workload
	// identity fails here instead of signing in as something else.
	for _, k := range []string{"AZURE_FEDERATED_TOKEN_FILE", "AZURE_CLIENT_ID", "AZURE_TENANT_ID"} {
		t.Setenv(k, "")
	}
	if _, err := azureClient(with(func(a *config.BlobAzure) {
		a.Credential = config.AzureWorkloadIdentity
	})); err == nil {
		t.Fatal("workload identity without a token must fail")
	}
}

func TestUnitLocation(t *testing.T) {
	cases := map[string]config.Blob{
		"":                         {Backend: "fs", FS: config.BlobFS{Root: "/srv/blobs"}},
		"s3://plans":               {Backend: "s3", S3: config.BlobS3{Bucket: "plans"}},
		"s3://plans/spaceweave":    {Backend: "s3", S3: config.BlobS3{Bucket: "plans", Prefix: "/spaceweave/"}},
		"gs://plans/a/b":           {Backend: "gcs", GCS: config.BlobGCS{Bucket: "plans", Prefix: "a/b"}},
		"http://azurite:10000/a/c": {Backend: "azure", Azure: config.BlobAzure{Endpoint: "http://azurite:10000/a/", Container: "c"}},
		"https://acct.blob.core.windows.net/c/p": {Backend: "azure", Azure: config.BlobAzure{
			Account: "acct", Container: "c", Prefix: "p",
		}},
		"azure:c": {Backend: "azure", Azure: config.BlobAzure{Container: "c", ConnectionString: "cs"}},
	}
	for wantLoc, b := range cases {
		if got := location(b); got != wantLoc {
			t.Errorf("%+v: %q, want %q", b, got, wantLoc)
		}
	}
}

func TestAccOpenBlobStoreOnMinIO(t *testing.T) {
	minio := containertest.MinIO(t)
	ctx := context.Background()
	admin, _, err := s3.NewClient(ctx, s3.ClientConfig{
		Endpoint: minio.URL, Region: "us-east-1", PathStyle: true,
		AccessKey: minio.User, SecretKey: minio.Password,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.CreateBucket(ctx, &awss3.CreateBucketInput{Bucket: aws.String("plans")}); err != nil {
		t.Fatal(err)
	}
	// The store reads credentials from the AWS chain, as it would in a
	// deployment, never from the configuration.
	t.Setenv("AWS_ACCESS_KEY_ID", minio.User)
	t.Setenv("AWS_SECRET_ACCESS_KEY", minio.Password)
	_, info, err := OpenBlobStore(ctx, config.Blob{Backend: "s3", S3: config.BlobS3{
		Bucket: "plans", Prefix: "spaceweave", Endpoint: minio.URL, Region: "us-east-1", PathStyle: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if info != (Storage{Backend: "s3", Location: "s3://plans/spaceweave", SignedURLs: true}) {
		t.Fatalf("%+v", info)
	}
	_, _, err = OpenBlobStore(ctx, config.Blob{Backend: "s3", S3: config.BlobS3{
		Bucket: "missing", Endpoint: minio.URL, Region: "us-east-1", PathStyle: true,
	}})
	if !errors.Is(err, ErrBlobStore) {
		t.Fatalf("a missing bucket must fail start-up: %v", err)
	}
}

func TestAccOpenBlobStoreOnFakeGCS(t *testing.T) {
	endpoint := containertest.FakeGCS(t)
	ctx := context.Background()
	admin, err := storage.NewClient(ctx, option.WithoutAuthentication(), option.WithEndpoint(endpoint))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	if err := admin.Bucket("plans").Create(ctx, "spaceweave", nil); err != nil {
		t.Fatal(err)
	}
	// The emulator variable is how a deployment points the SDK at an
	// emulator: it then sends no credentials. Naming a signer makes the
	// store sign through IAM signBlob, whatever this machine's own
	// credentials are.
	t.Setenv("STORAGE_EMULATOR_HOST", strings.TrimSuffix(strings.TrimPrefix(endpoint, "http://"), "/storage/v1/"))
	_, info, err := OpenBlobStore(ctx, config.Blob{Backend: "gcs", GCS: config.BlobGCS{
		Bucket: "plans", Endpoint: endpoint, GoogleAccessID: "signer@example.iam.gserviceaccount.com",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if info != (Storage{Backend: "gcs", Location: "gs://plans", SignedURLs: true}) {
		t.Fatalf("%+v", info)
	}
}

func TestAccOpenBlobStoreOnAzurite(t *testing.T) {
	az := containertest.Azurite(t)
	ctx := context.Background()
	cred, err := container.NewSharedKeyCredential(az.Account, az.Key)
	if err != nil {
		t.Fatal(err)
	}
	cc, err := container.NewClientWithSharedKeyCredential(az.ServiceURL+"plans", cred, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cc.Create(ctx, nil); err != nil {
		t.Fatal(err)
	}
	_, info, err := OpenBlobStore(ctx, config.Blob{Backend: "azure", Azure: config.BlobAzure{
		Endpoint: az.ServiceURL, Account: az.Account, Container: "plans", AccountKey: az.Key,
	}})
	if err != nil {
		t.Fatal(err)
	}
	wantLoc := strings.TrimSuffix(az.ServiceURL, "/") + "/plans"
	if info != (Storage{Backend: "azure", Location: wantLoc, SignedURLs: true}) {
		t.Fatalf("%+v", info)
	}
}

func want(t *testing.T, got, wantValue string) {
	t.Helper()
	if got != wantValue {
		t.Errorf("%q, want %q", got, wantValue)
	}
}

// probeFake fails at one step of the probe.
type probeFake struct {
	blob.Store
	beginErr, commitErr error
	exists              bool
}

func (f probeFake) BeginUpload(context.Context, ...blob.UploadOption) (blob.Upload, error) {
	return probeUpload{err: f.commitErr}, f.beginErr
}

func (f probeFake) Exists(context.Context, string) (bool, error) { return f.exists, nil }

type probeUpload struct {
	blob.Upload
	err error
}

func (u probeUpload) Commit(context.Context, blob.Digests) (blob.Info, error) {
	return blob.Info{}, u.err
}

func TestUnitProbeStoreFailures(t *testing.T) {
	boom := errors.New("boom")
	cases := map[string]probeFake{
		"cannot begin":  {beginErr: boom},
		"cannot commit": {commitErr: boom},
		"not read back": {},
	}
	for name, f := range cases {
		if err := probeStore(t.Context(), f); err == nil {
			t.Errorf("%s: the probe passed", name)
		}
	}
	if err := probeStore(t.Context(), probeFake{exists: true}); err != nil {
		t.Fatal(err)
	}
}
