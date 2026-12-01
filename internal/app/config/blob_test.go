package config

import (
	"errors"
	"strings"
	"testing"
)

func TestUnitBlobFile(t *testing.T) {
	c, err := Load(write(t, `
blob:
  backend: gcs
  gcs:
    bucket: plans
    prefix: spaceweave
    googleAccessId: signer@example.iam.gserviceaccount.com
    partSize: 16MiB
`), true, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	g := c.Blob.GCS
	if c.Blob.Backend != "gcs" || g.Bucket != "plans" || g.Prefix != "spaceweave" ||
		g.GoogleAccessID != "signer@example.iam.gserviceaccount.com" || g.PartSize != 16<<20 {
		t.Fatalf("%+v", c.Blob)
	}
}

// A secret written into the file is refused rather than read, so it can
// never sit in a spaceweave.yaml that gets committed.
func TestUnitBlobSecretsAreNotFileSettings(t *testing.T) {
	for _, key := range []string{"account_key", "sas_token", "connection_string"} {
		_, err := Load(write(t, "blob:\n  azure:\n    "+key+": secret\n"), true, env(nil))
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), key) {
			t.Errorf("%s in the file: %v", key, err)
		}
	}
}

func TestUnitBlobEnvironment(t *testing.T) {
	vars := map[string]string{"SPACEWEAVE_BLOB_S3_PATH_STYLE": "true"}
	var b Blob
	for k := range b.strings() {
		vars[k] = k
	}
	vars["SPACEWEAVE_BLOB_BACKEND"] = "s3"
	c, err := Load("none", false, env(vars))
	if err != nil {
		t.Fatal(err)
	}
	for k, p := range c.Blob.strings() {
		if *p != vars[k] {
			t.Errorf("%s set %q", k, *p)
		}
	}
	if !c.Blob.S3.PathStyle {
		t.Error("SPACEWEAVE_BLOB_S3_PATH_STYLE was not read")
	}
	for k := range vars {
		if _, ok := Env[k]; !ok {
			t.Errorf("Env does not document %s", k)
		}
	}
	want := map[string]string{
		"SPACEWEAVE_BLOB_BACKEND":                          "blob.backend",
		"SPACEWEAVE_BLOB_S3_PATH_STYLE":                    "blob.s3.pathStyle",
		"SPACEWEAVE_BLOB_AZURE_MANAGED_IDENTITY_CLIENT_ID": "blob.azure.managedIdentityClientId",
		"SPACEWEAVE_BLOB_AZURE_SAS_TOKEN":                  "blob.azure.sas_token (environment only)",
	}
	for k, setting := range want {
		if Env[k] != setting {
			t.Errorf("Env[%s] = %q, want %q", k, Env[k], setting)
		}
	}
	if _, err := Load("none", false, env(map[string]string{"SPACEWEAVE_BLOB_S3_PATH_STYLE": "maybe"})); !errors.Is(err, ErrInvalid) {
		t.Errorf("a bad path style: %v", err)
	}
}

func TestUnitBlobValidate(t *testing.T) {
	azure := func(c *Config) {
		c.Blob = Blob{Backend: "azure", Azure: BlobAzure{Account: "acct", Container: "plans"}}
	}
	cases := map[string]func(*Config){
		"backend":     func(c *Config) { c.Blob.Backend = "tape" },
		"fs root":     func(c *Config) { c.Blob.FS.Root = "" },
		"s3 bucket":   func(c *Config) { c.Blob.Backend = "s3" },
		"gcs bucket":  func(c *Config) { c.Blob.Backend = "gcs" },
		"gcs small":   func(c *Config) { c.Blob = Blob{Backend: "gcs", GCS: BlobGCS{Bucket: "b", PartSize: 512 << 10}} },
		"gcs aligned": func(c *Config) { c.Blob = Blob{Backend: "gcs", GCS: BlobGCS{Bucket: "b", PartSize: 1<<20 + 1}} },
		"azure container": func(c *Config) {
			azure(c)
			c.Blob.Azure.Container = ""
		},
		"azure account": func(c *Config) {
			azure(c)
			c.Blob.Azure.Account = ""
		},
		"azure credential": func(c *Config) {
			azure(c)
			c.Blob.Azure.Credential = "password"
		},
		"azure key":    func(c *Config) { azure(c); c.Blob.Azure.Credential = AzureSharedKey },
		"azure sas":    func(c *Config) { azure(c); c.Blob.Azure.Credential = AzureSAS },
		"azure conn":   func(c *Config) { azure(c); c.Blob.Azure.Credential = AzureConnectionString },
		"azure block":  func(c *Config) { azure(c); c.Blob.Azure.PartSize = 4001 << 20 },
		"azure copy":   func(c *Config) { azure(c); c.Blob.Azure.CopyRangeSize = 4001 << 20 },
		"azure concur": func(c *Config) { azure(c); c.Blob.Azure.Concurrency = -1 },
	}
	for name, breakIt := range cases {
		c := Default()
		breakIt(&c)
		if err := c.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	good := []Blob{
		{Backend: "s3", S3: BlobS3{Bucket: "b"}},
		{Backend: "gcs", GCS: BlobGCS{Bucket: "b", PartSize: 8 << 20}},
		{Backend: "azure", Azure: BlobAzure{Account: "a", Container: "c"}},
		{Backend: "azure", Azure: BlobAzure{Container: "c", ConnectionString: "UseDevelopmentStorage=true"}},
		{Backend: "azure", Azure: BlobAzure{Endpoint: "http://azurite:10000/a/", Container: "c", AccountKey: "k"}},
		{Backend: "azure", Azure: BlobAzure{Account: "a", Container: "c", SASToken: "sv=1"}},
	}
	for _, b := range good {
		c := Default()
		c.Blob = b
		if err := c.Validate(); err != nil {
			t.Errorf("%+v: %v", b, err)
		}
	}
}

func TestUnitEffectiveCredential(t *testing.T) {
	cases := map[string]BlobAzure{
		AzureDefault:          {},
		AzureConnectionString: {ConnectionString: "c", AccountKey: "k"},
		AzureSharedKey:        {AccountKey: "k", SASToken: "s"},
		AzureSAS:              {SASToken: "s"},
		AzureWorkloadIdentity: {Credential: AzureWorkloadIdentity, AccountKey: "k"},
	}
	for want, a := range cases {
		if got := a.EffectiveCredential(); got != want {
			t.Errorf("%+v: %s, want %s", a, got, want)
		}
	}
}

func TestUnitByteSize(t *testing.T) {
	for in, want := range map[string]ByteSize{
		"0": 0, "1024": 1024, "512KiB": 512 << 10, "16 MiB": 16 << 20, "2GiB": 2 << 30, "7B": 7,
	} {
		if got, err := ParseByteSize(in); err != nil || got != want {
			t.Errorf("%q: %d %v", in, got, err)
		}
	}
	for _, in := range []string{"", "-1", "1TB", "lots", "9999999999GiB"} {
		if _, err := ParseByteSize(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", in, err)
		}
	}
	for b, want := range map[ByteSize]string{0: "0", 1000: "1000", 2048: "2KiB", 3 << 20: "3MiB", 1 << 30: "1GiB"} {
		if b.String() != want {
			t.Errorf("%d: %s", b, b.String())
		}
	}
	if _, err := Load(write(t, "blob:\n  gcs:\n    partSize: huge\n"), true, env(nil)); !errors.Is(err, ErrInvalid) {
		t.Errorf("a bad size in the file: %v", err)
	}
}
