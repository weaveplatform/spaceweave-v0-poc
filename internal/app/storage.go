package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"

	"github.com/weaveplatform/spaceweave/internal/app/config"
	"github.com/weaveplatform/spaceweave/internal/platform/blob"
	"github.com/weaveplatform/spaceweave/internal/platform/blob/azure"
	"github.com/weaveplatform/spaceweave/internal/platform/blob/fs"
	"github.com/weaveplatform/spaceweave/internal/platform/blob/gcs"
	"github.com/weaveplatform/spaceweave/internal/platform/blob/s3"
	"github.com/weaveplatform/spaceweave/internal/platform/blob/session"
)

// ErrBlobStore reports a blob store that could not be built or reached.
var ErrBlobStore = errors.New("blob store")

// errUnknownBackend is for a caller that skipped config.Validate, which
// refuses any backend buildBlobStore does not know.
var errUnknownBackend = errors.New("unknown backend")

// Storage is what the REST surfaces report about the blob store.
type Storage struct {
	// Backend is fs, s3, gcs or azure.
	Backend string
	// Location is the bucket or container as a URL, without credentials;
	// empty for fs, because the operator surface never shows local paths.
	Location string
	// SignedURLs says the store can hand out time-limited download URLs on
	// the object store itself, so downloads need not stream through the
	// server.
	SignedURLs bool
}

// emptySHA256 is the digest of no bytes, which the start-up probe stores.
const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// probeTimeout bounds the reachability probe, so a wrong endpoint fails
// start-up promptly instead of after the SDK's retries run out.
const probeTimeout = 30 * time.Second

// OpenBlobStore builds the store b configures and checks that it can write
// and read: a wrong bucket, region or credential fails start-up here rather
// than the first upload. Upload sessions are held in memory, because an
// upload lasts one HTTP request.
func OpenBlobStore(ctx context.Context, b config.Blob) (blob.Store, Storage, error) {
	st, err := buildBlobStore(ctx, b, session.NewMemory())
	if err != nil {
		return nil, Storage{}, fmt.Errorf("%w: %s: %w", ErrBlobStore, b.Backend, err)
	}
	probe, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	if err := probeStore(probe, st); err != nil {
		where := location(b)
		if where == "" {
			where = b.FS.Root // a local error, so the path may show
		}
		return nil, Storage{}, fmt.Errorf("%w: %s at %s does not answer: %w",
			ErrBlobStore, b.Backend, where, err)
	}
	signer, _ := st.(blob.Signer)
	return st, Storage{
		Backend:    b.Backend,
		Location:   location(b),
		SignedURLs: signer != nil && signer.Signs(blob.ViaStorage),
	}, nil
}

// probeStore stores the empty blob and reads it back. A read alone cannot
// tell a missing bucket from a missing blob (S3 answers both HEADs with a
// bare 404), and a server that cannot write is as broken as one that cannot
// reach the store. The empty blob is content addressed, so every start
// stores the same zero-byte object, at most once.
func probeStore(ctx context.Context, st blob.Store) error {
	up, err := st.BeginUpload(ctx)
	if err != nil {
		return fmt.Errorf("write: %w", err)
	}
	if _, err := up.Commit(ctx, blob.Digests{SHA256: emptySHA256}); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	if ok, err := st.Exists(ctx, emptySHA256); err != nil || !ok {
		return fmt.Errorf("read back: %w", errors.Join(err, blob.ErrNotFound))
	}
	return nil
}

func buildBlobStore(
	ctx context.Context,
	b config.Blob,
	sessions session.Store,
) (blob.Store, error) {
	switch b.Backend {
	case config.BlobFSBackend:
		return fs.New(b.FS.Root) //nolint:wrapcheck // wrapped with the backend by OpenBlobStore
	case config.BlobS3Backend:
		client, presign, err := s3.NewClient(ctx, s3.ClientConfig{
			Endpoint: b.S3.Endpoint, Region: b.S3.Region, PathStyle: b.S3.PathStyle,
			Profile: b.S3.Profile,
		})
		if err != nil {
			return nil, err //nolint:wrapcheck // as above
		}
		return s3.New(client, s3.Options{ //nolint:wrapcheck // as above
			Bucket: b.S3.Bucket, Prefix: b.S3.Prefix, Sessions: sessions, Presign: presign,
		})
	case config.BlobGCSBackend:
		cc := gcs.ClientConfig{
			Endpoint: b.GCS.Endpoint, CredentialsFile: b.GCS.CredentialsFile,
			GoogleAccessID: b.GCS.GoogleAccessID,
		}
		api, err := gcs.NewAPI(ctx, b.GCS.Bucket, cc)
		if err != nil {
			return nil, err //nolint:wrapcheck // as above
		}
		return gcs.New(api, gcs.Options{ //nolint:wrapcheck // as above
			Prefix: b.GCS.Prefix, PartSize: int64(b.GCS.PartSize), Sessions: sessions,
			Presign: cc.CanSign(), SignsOverNetwork: cc.SignsOverNetwork(),
		})
	case config.BlobAzureBackend:
		cc, err := azureClient(b.Azure)
		if err != nil {
			return nil, err
		}
		api, err := azure.NewAPI(cc)
		if err != nil {
			return nil, err //nolint:wrapcheck // as above
		}
		return azure.New(api, azure.Options{ //nolint:wrapcheck // as above
			Prefix: b.Azure.Prefix, PartSize: int64(b.Azure.PartSize),
			CopyRangeSize: int64(b.Azure.CopyRangeSize), Concurrency: b.Azure.Concurrency,
			Sessions: sessions, Presign: cc.CanSign(),
		})
	default:
		return nil, fmt.Errorf("%w %q", errUnknownBackend, b.Backend)
	}
}

func azureClient(a config.BlobAzure) (azure.ClientConfig, error) {
	cc := azure.ClientConfig{ServiceURL: a.Endpoint, Container: a.Container, Account: a.Account}
	switch a.EffectiveCredential() {
	case config.AzureConnectionString:
		cc.ConnectionString = a.ConnectionString
	case config.AzureSharedKey:
		cc.AccountKey = a.AccountKey
	case config.AzureSAS:
		cc.SASToken = a.SASToken
	case config.AzureManagedIdentity:
		cc.ManagedIdentityClientID = a.ManagedIdentityClientID
	case config.AzureWorkloadIdentity:
		// Explicitly, rather than through DefaultAzureCredential's chain,
		// so a pod without the federated token fails at start-up instead of
		// falling through to another identity.
		cred, err := azidentity.NewWorkloadIdentityCredential(nil)
		if err != nil {
			return cc, fmt.Errorf("workload identity: %w", err)
		}
		cc.Credential = cred
	}
	return cc, nil
}

// location names where b stores blobs, for operators and logs.
func location(b config.Blob) string {
	join := func(base, prefix string) string {
		if prefix = strings.Trim(prefix, "/"); prefix != "" {
			return base + "/" + prefix
		}
		return base
	}
	switch b.Backend {
	case config.BlobS3Backend:
		return join("s3://"+b.S3.Bucket, b.S3.Prefix)
	case config.BlobGCSBackend:
		return join("gs://"+b.GCS.Bucket, b.GCS.Prefix)
	case config.BlobAzureBackend:
		a := b.Azure
		switch {
		case a.Endpoint != "":
			return join(strings.TrimSuffix(a.Endpoint, "/")+"/"+a.Container, a.Prefix)
		case a.Account != "":
			return join("https://"+a.Account+".blob.core.windows.net/"+a.Container, a.Prefix)
		default: // a connection string names the account
			return join("azure:"+a.Container, a.Prefix)
		}
	default:
		return ""
	}
}
