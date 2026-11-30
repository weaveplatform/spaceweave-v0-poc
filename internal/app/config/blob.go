package config

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Blob configures the content-addressed blob store: fs on local disk, or
// an S3, GCS or Azure bucket.
//
// Secrets (an Azure account key, SAS token or connection string) are read
// from the environment only and have no YAML key, so the strict decoder
// refuses one written into a file that might be committed. AWS and Google
// credentials never pass through this configuration at all: their SDKs read
// their own chains (environment, shared profile, workload identity).
type Blob struct {
	Backend string    `yaml:"backend"`
	FS      BlobFS    `yaml:"fs"`
	S3      BlobS3    `yaml:"s3"`
	GCS     BlobGCS   `yaml:"gcs"`
	Azure   BlobAzure `yaml:"azure"`
}

// BlobFS stores blobs under a local directory.
type BlobFS struct {
	Root string `yaml:"root"`
}

// BlobS3 is an S3-compatible bucket.
type BlobS3 struct {
	Bucket string `yaml:"bucket"`
	Prefix string `yaml:"prefix"`
	// Endpoint is set for MinIO and other S3-compatible stores; empty is AWS.
	Endpoint string `yaml:"endpoint"`
	// Region empty falls back to the AWS chain (AWS_REGION, the profile).
	Region    string `yaml:"region"`
	PathStyle bool   `yaml:"pathStyle"`
	Profile   string `yaml:"profile"`
}

// BlobGCS is a Google Cloud Storage bucket.
type BlobGCS struct {
	Bucket   string `yaml:"bucket"`
	Prefix   string `yaml:"prefix"`
	Endpoint string `yaml:"endpoint"`
	// CredentialsFile empty means Application Default Credentials.
	CredentialsFile string `yaml:"credentialsFile"`
	// GoogleAccessID is the service account that signs download URLs when
	// the credentials alone do not name one (a user's ADC login, say).
	GoogleAccessID string   `yaml:"googleAccessId"`
	PartSize       ByteSize `yaml:"partSize"`
}

// BlobAzure is an Azure Blob Storage container.
type BlobAzure struct {
	Account   string `yaml:"account"`
	Endpoint  string `yaml:"endpoint"`
	Container string `yaml:"container"`
	Prefix    string `yaml:"prefix"`
	// Credential is one of AzureCredentials. Empty picks connection_string,
	// shared_key or sas when that secret is set, otherwise default.
	Credential              string   `yaml:"credential"`
	ManagedIdentityClientID string   `yaml:"managedIdentityClientId"`
	PartSize                ByteSize `yaml:"partSize"`
	CopyRangeSize           ByteSize `yaml:"copyRangeSize"`
	Concurrency             int      `yaml:"concurrency"`
	// Secrets, from the environment only.
	AccountKey       string `yaml:"-"`
	SASToken         string `yaml:"-"`
	ConnectionString string `yaml:"-"`
}

// Blob backends.
const (
	BlobFSBackend    = "fs"
	BlobS3Backend    = "s3"
	BlobGCSBackend   = "gcs"
	BlobAzureBackend = "azure"
)

// BlobBackends are the accepted blob.backend values.
var BlobBackends = []string{BlobFSBackend, BlobS3Backend, BlobGCSBackend, BlobAzureBackend}

// Azure credentials.
const (
	AzureSharedKey        = "shared_key"
	AzureSAS              = "sas"
	AzureConnectionString = "connection_string"
	AzureDefault          = "default"
	AzureManagedIdentity  = "managed_identity"
	AzureWorkloadIdentity = "workload_identity"
)

// AzureCredentials are the accepted blob.azure.credential values.
var AzureCredentials = []string{
	AzureSharedKey, AzureSAS, AzureConnectionString,
	AzureDefault, AzureManagedIdentity, AzureWorkloadIdentity,
}

// Limits the services enforce, checked here so a wrong size fails at start
// rather than on the first large upload.
const (
	gcsMinPart    = 1 << 20   // GCS's smallest resumable chunk
	gcsPartAlign  = 256 << 10 // GCS chunks are multiples of 256 KiB
	azureMaxBlock = 4000 << 20
)

// EffectiveCredential is the credential the azure backend signs in with.
func (a BlobAzure) EffectiveCredential() string {
	switch {
	case a.Credential != "":
		return a.Credential
	case a.ConnectionString != "":
		return AzureConnectionString
	case a.AccountKey != "":
		return AzureSharedKey
	case a.SASToken != "":
		return AzureSAS
	default:
		return AzureDefault
	}
}

// strings maps each string setting of b to its environment variable.
func (b *Blob) strings() map[string]*string {
	return map[string]*string{
		"SPACEWEAVE_BLOB_BACKEND":                          &b.Backend,
		"SPACEWEAVE_BLOB_FS_ROOT":                          &b.FS.Root,
		"SPACEWEAVE_BLOB_S3_BUCKET":                        &b.S3.Bucket,
		"SPACEWEAVE_BLOB_S3_PREFIX":                        &b.S3.Prefix,
		"SPACEWEAVE_BLOB_S3_ENDPOINT":                      &b.S3.Endpoint,
		"SPACEWEAVE_BLOB_S3_REGION":                        &b.S3.Region,
		"SPACEWEAVE_BLOB_S3_PROFILE":                       &b.S3.Profile,
		"SPACEWEAVE_BLOB_GCS_BUCKET":                       &b.GCS.Bucket,
		"SPACEWEAVE_BLOB_GCS_PREFIX":                       &b.GCS.Prefix,
		"SPACEWEAVE_BLOB_GCS_ENDPOINT":                     &b.GCS.Endpoint,
		"SPACEWEAVE_BLOB_GCS_CREDENTIALS_FILE":             &b.GCS.CredentialsFile,
		"SPACEWEAVE_BLOB_GCS_GOOGLE_ACCESS_ID":             &b.GCS.GoogleAccessID,
		"SPACEWEAVE_BLOB_AZURE_ACCOUNT":                    &b.Azure.Account,
		"SPACEWEAVE_BLOB_AZURE_ENDPOINT":                   &b.Azure.Endpoint,
		"SPACEWEAVE_BLOB_AZURE_CONTAINER":                  &b.Azure.Container,
		"SPACEWEAVE_BLOB_AZURE_PREFIX":                     &b.Azure.Prefix,
		"SPACEWEAVE_BLOB_AZURE_CREDENTIAL":                 &b.Azure.Credential,
		"SPACEWEAVE_BLOB_AZURE_MANAGED_IDENTITY_CLIENT_ID": &b.Azure.ManagedIdentityClientID,
		"SPACEWEAVE_BLOB_AZURE_ACCOUNT_KEY":                &b.Azure.AccountKey,
		"SPACEWEAVE_BLOB_AZURE_SAS_TOKEN":                  &b.Azure.SASToken,
		"SPACEWEAVE_BLOB_AZURE_CONNECTION_STRING":          &b.Azure.ConnectionString,
	}
}

func (b *Blob) applyEnv(getenv func(string) (string, bool)) error {
	for k, p := range b.strings() {
		if v, ok := getenv(k); ok {
			*p = v
		}
	}
	if v, ok := getenv("SPACEWEAVE_BLOB_S3_PATH_STYLE"); ok {
		on, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("%w: SPACEWEAVE_BLOB_S3_PATH_STYLE=%q: %w", ErrInvalid, v, err)
		}
		b.S3.PathStyle = on
	}
	return nil
}

func (b Blob) validate(bad func(string, ...any)) {
	switch b.Backend {
	case BlobFSBackend:
		if b.FS.Root == "" {
			bad("blob.fs.root must be set")
		}
	case BlobS3Backend:
		if b.S3.Bucket == "" {
			bad("blob.s3.bucket must be set")
		}
	case BlobGCSBackend:
		if b.GCS.Bucket == "" {
			bad("blob.gcs.bucket must be set")
		}
		if p := b.GCS.PartSize; p != 0 && (p < gcsMinPart || p%gcsPartAlign != 0) {
			bad("blob.gcs.partSize %s must be a multiple of 256KiB and at least 1MiB", p)
		}
	case BlobAzureBackend:
		b.Azure.validate(bad)
	default:
		bad("blob.backend must be one of %v, got %q", BlobBackends, b.Backend)
	}
}

func (a BlobAzure) validate(bad func(string, ...any)) {
	if a.Container == "" {
		bad("blob.azure.container must be set")
	}
	needsAccount := true
	switch c := a.EffectiveCredential(); c {
	case AzureConnectionString:
		needsAccount = false // the connection string names the account
		if a.ConnectionString == "" {
			bad(
				"blob.azure.credential connection_string needs SPACEWEAVE_BLOB_AZURE_CONNECTION_STRING",
			)
		}
	case AzureSharedKey:
		if a.AccountKey == "" {
			bad("blob.azure.credential shared_key needs SPACEWEAVE_BLOB_AZURE_ACCOUNT_KEY")
		}
	case AzureSAS:
		if a.SASToken == "" {
			bad("blob.azure.credential sas needs SPACEWEAVE_BLOB_AZURE_SAS_TOKEN")
		}
	case AzureDefault, AzureManagedIdentity, AzureWorkloadIdentity:
	default:
		needsAccount = false
		bad("blob.azure.credential must be one of %v, got %q", AzureCredentials, c)
	}
	if needsAccount && a.Account == "" && a.Endpoint == "" {
		bad("blob.azure.account (or endpoint) must be set")
	}
	if a.PartSize > azureMaxBlock {
		bad("blob.azure.partSize %s exceeds Azure's 4000MiB block limit", a.PartSize)
	}
	if a.CopyRangeSize > azureMaxBlock {
		bad("blob.azure.copyRangeSize %s exceeds Azure's 4000MiB limit", a.CopyRangeSize)
	}
	if a.Concurrency < 0 {
		bad("blob.azure.concurrency can't be negative")
	}
}

// camel turns a snake_case field into the file's camelCase key.
func camel(field string) string {
	words := strings.Split(field, "_")
	for i := 1; i < len(words); i++ {
		words[i] = strings.ToUpper(words[i][:1]) + words[i][1:]
	}
	return strings.Join(words, "")
}

// ByteSize is a size in bytes, written as a plain number of bytes or with a
// binary suffix: "512KiB", "16MiB", "1GiB".
type ByteSize int64

var sizeUnits = []struct {
	suffix string
	mult   int64
}{{"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10}, {"B", 1}}

// ParseByteSize reads a ByteSize.
func ParseByteSize(s string) (ByteSize, error) {
	s = strings.TrimSpace(s)
	mult := int64(1)
	for _, u := range sizeUnits {
		if num, ok := strings.CutSuffix(s, u.suffix); ok {
			s, mult = strings.TrimSpace(num), u.mult
			break
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > (1<<62)/mult {
		return 0, fmt.Errorf(
			"%w: size %q: want bytes or a number with KiB, MiB or GiB",
			ErrInvalid,
			s,
		)
	}
	return ByteSize(n * mult), nil
}

// String renders the size with the largest exact binary suffix.
func (b ByteSize) String() string {
	for _, u := range sizeUnits[:3] {
		if b != 0 && int64(b)%u.mult == 0 {
			return strconv.FormatInt(int64(b)/u.mult, 10) + u.suffix
		}
	}
	return strconv.FormatInt(int64(b), 10)
}

// UnmarshalYAML accepts a number of bytes or a suffixed string.
func (b *ByteSize) UnmarshalYAML(n *yaml.Node) error {
	v, err := ParseByteSize(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", n.Line, err)
	}
	*b = v
	return nil
}

// blobEnv maps each blob environment variable to the setting it sets,
// for Env: SPACEWEAVE_BLOB_S3_PATH_STYLE is blob.s3.pathStyle.
func blobEnv() map[string]string {
	var b Blob
	env := map[string]string{}
	for k := range b.strings() {
		env[k] = ""
	}
	env["SPACEWEAVE_BLOB_S3_PATH_STYLE"] = ""
	for k := range env {
		sub, field, ok := strings.Cut(
			strings.ToLower(strings.TrimPrefix(k, "SPACEWEAVE_BLOB_")),
			"_",
		)
		switch {
		case !ok:
			env[k] = "blob." + sub
		case slices.Contains([]string{"account_key", "sas_token", "connection_string"}, field):
			env[k] = "blob." + sub + "." + field + " (environment only)"
		default:
			env[k] = "blob." + sub + "." + camel(field)
		}
	}
	return env
}
