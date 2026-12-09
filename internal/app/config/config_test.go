package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "spaceweave.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUnitDefaultsWhenNoFile(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "none.yaml"), false, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c, Default()) {
		t.Fatalf("got %+v", c)
	}
	if _, err := Load(
		filepath.Join(t.TempDir(), "none.yaml"),
		true,
		env(nil),
	); !errors.Is(
		err,
		ErrMissing,
	) {
		t.Fatalf("a named config file must exist: %v", err)
	}
	if _, err := Load(t.TempDir(), false, env(nil)); err == nil || errors.Is(err, ErrMissing) {
		t.Fatalf("a directory is a read error: %v", err)
	}
}

func TestUnitEmptyFileIsAllDefaults(t *testing.T) {
	c, err := Load(write(t, ""), true, env(nil))
	if err != nil || !reflect.DeepEqual(c, Default()) {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestUnitFileThenEnvironment(t *testing.T) {
	p := write(t, `
inbox: plans/in
workers: 2
serve:
  site: www
  hosts: [studio.local]
effort: xhigh
limits:
  maxUsd: 4.5
  timeout: 10m
prices:
  input: 3
`)
	c, err := Load(
		p,
		true,
		env(
			map[string]string{
				"SPACEWEAVE_INBOX":   "/drop",
				"SPACEWEAVE_MAX_USD": "2",
				"SPACEWEAVE_WORKERS": "3",
				"SPACEWEAVE_MODEL":   "claude-sonnet-5-5",
				"SPACEWEAVE_ADDR":    ":9000",
				"SPACEWEAVE_TRACER":  "claude",
			},
		),
	)
	if err != nil {
		t.Fatal(err)
	}
	if c.Inbox != "/drop" || c.Workers != 3 || c.Limits.MaxUSD != 2 ||
		c.Model != "claude-sonnet-5-5" ||
		c.Serve.Addr != ":9000" ||
		c.Tracer != TracerClaude {
		t.Fatalf("environment wins over the file: %+v", c)
	}
	if c.Effort != "xhigh" || c.Limits.Timeout != 10*time.Minute || c.Prices.Input != 3 ||
		c.Prices.Output != 20 ||
		c.Limits.MaxTurns != 120 ||
		c.Serve.Site != "www" ||
		len(c.Serve.Hosts) != 1 {
		t.Fatalf("file values merge over defaults: %+v", c)
	}
}

func TestUnitProfileSetting(t *testing.T) {
	p := write(t, "profile: acme\n")
	c, err := Load(p, true, env(nil))
	if err != nil || c.Profile != "acme" {
		t.Fatalf("from the file: %+v %v", c.Profile, err)
	}
	c, err = Load(p, true, env(map[string]string{"SPACEWEAVE_PROFILE": "globex"}))
	if err != nil || c.Profile != "globex" {
		t.Fatalf("the environment wins over the file: %+v %v", c.Profile, err)
	}
	if _, err := Load(
		p,
		true,
		env(map[string]string{"SPACEWEAVE_PROFILE": "Not a name"}),
	); !errors.Is(
		err,
		ErrInvalid,
	) {
		t.Fatalf("a profile name that isn't a file name: %v", err)
	}
}

func TestUnitStrictFile(t *testing.T) {
	_, err := Load(write(t, "limits:\n  maxUSD: 100\n"), true, env(nil))
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "maxUSD") {
		t.Fatalf("a misspelt key must be rejected, not ignored: %v", err)
	}
	if _, err := Load(write(t, "workers: [1"), true, env(nil)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad YAML: %v", err)
	}
}

func TestUnitBadEnvironment(t *testing.T) {
	for _, k := range []string{"SPACEWEAVE_WORKERS", "SPACEWEAVE_MAX_USD"} {
		if _, err := Load(
			"none",
			false,
			env(map[string]string{k: "lots"}),
		); !errors.Is(
			err,
			ErrInvalid,
		) {
			t.Errorf("%s: %v", k, err)
		}
	}
}

func TestUnitValidate(t *testing.T) {
	cases := map[string]func(*Config){
		"missing path": func(c *Config) { c.Validator = "" },
		"workers":      func(c *Config) { c.Workers = 0 },
		"effort":       func(c *Config) { c.Effort = "extreme" },
		"tracer":       func(c *Config) { c.Tracer = "magic" },
		"limits":       func(c *Config) { c.Limits.MaxUSD = 0 },
		"prices":       func(c *Config) { c.Prices.CacheRead = -1 },
		"settle":       func(c *Config) { c.Settle = -time.Second },
		"serve":        func(c *Config) { c.Serve.Site = "" },
		"rate":         func(c *Config) { c.Serve.RateLimits.Expensive.Per = time.Millisecond },
		"profile path": func(c *Config) { c.Profile = "../acme" },
		"builtin":      func(c *Config) { c.Profile = "generic" },
	}
	for name, breakIt := range cases {
		c := Default()
		breakIt(&c)
		if err := c.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(Env) != 15+22 { // 22 blob variables, checked in TestUnitBlobEnvironment
		t.Fatal("Env documents every variable applyEnv reads")
	}
}

// The example file documents every key with its default; this keeps it
// from drifting when a default changes.
func TestUnitExampleFileIsTheDefaults(t *testing.T) {
	c, err := Load(filepath.Join("..", "..", "..", "spaceweave.example.yaml"), true, env(nil))
	if err != nil || !reflect.DeepEqual(c, Default()) {
		t.Fatalf("spaceweave.example.yaml: %+v %v", c, err)
	}
}

func TestUnitDatabase(t *testing.T) {
	c := Default()
	if got := c.DatabaseURL(); got != "sqlite:"+filepath.Join(c.Output, ".spaceweave.db") {
		t.Fatalf("default database %q", got)
	}
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, "c.yaml")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	c, err := Load(write("database:\n  url: postgres://sw@db/sw\n"), true, env(nil))
	if err != nil || c.DatabaseURL() != "postgres://sw@db/sw" {
		t.Fatalf("file url: %q %v", c.DatabaseURL(), err)
	}
	_, err = Load(write("database:\n  url: postgres://sw:hunter2@db/sw\n"), true, env(nil))
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "must not hold a password") {
		t.Fatalf("password in the file: %v", err)
	}
	c, err = Load(filepath.Join(dir, "none.yaml"), false,
		env(map[string]string{"SPACEWEAVE_DATABASE_URL": "postgres://sw:hunter2@db/sw"}))
	if err != nil || c.DatabaseURL() != "postgres://sw:hunter2@db/sw" {
		t.Fatalf("environment url: %q %v", c.DatabaseURL(), err)
	}
	c, err = Load(write("database:\n  identityUrl: postgres://id@db/sw?search_path=identity\n"), true, env(nil))
	if err != nil || c.DatabaseURLFor("identity") != "postgres://id@db/sw?search_path=identity" ||
		c.DatabaseURLFor("workplace") != c.DatabaseURL() {
		t.Fatalf("identity url: %q %v", c.DatabaseURLFor("identity"), err)
	}
	if c := Default(); c.DatabaseURLFor("identity") != c.DatabaseURL() {
		t.Fatal("identity shares the database by default")
	}
	_, err = Load(write("database:\n  identityUrl: postgres://id:pw@db/sw\n"), true, env(nil))
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "database.identityUrl must not hold a password") {
		t.Fatalf("identity password in the file: %v", err)
	}
	for _, bad := range []string{"mysql://db/sw", "sqlite:", "db.sqlite"} {
		c := Default()
		c.Database.URL = bad
		if err := c.Validate(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestUnitRateLimits(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(p, []byte("serve:\n  rateLimits:\n    standard: {requests: 100, per: 10s}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(p, true, env(map[string]string{"SPACEWEAVE_RATE_EXPENSIVE": "0/1m"}))
	if err != nil || c.Serve.RateLimits.Standard.Requests != 100 || c.Serve.RateLimits.Standard.Per != 10*time.Second ||
		c.Serve.RateLimits.Expensive.Requests != 0 {
		t.Fatalf("%+v %v", c.Serve.RateLimits, err)
	}
	c, err = Load(p, true, env(map[string]string{"SPACEWEAVE_RATE_STANDARD": "5/1m"}))
	if err != nil || c.Serve.RateLimits.Standard.Requests != 5 {
		t.Fatalf("environment over file: %+v %v", c.Serve.RateLimits, err)
	}
	if _, err := Load(p, true, env(map[string]string{"SPACEWEAVE_RATE_STANDARD": "lots"})); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad rate: %v", err)
	}
	if err := os.WriteFile(p, []byte("serve:\n  rateLimits:\n    standard: {requests: 100, window: 10s}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p, true, env(nil)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown key: %v", err)
	}
}

func TestUnitTelemetrySetting(t *testing.T) {
	const key = "SPACEWEAVE_TELEMETRY_ENDPOINT"
	const fromFile = "http://file:4318"
	const fromEnv = "http://env:4318"
	p := write(t, "telemetry: {endpoint: "+fromFile+"}")
	for _, tc := range []struct {
		name string
		vars map[string]string
		want string
	}{
		{"file", nil, fromFile},
		{"environment", map[string]string{key: fromEnv}, fromEnv},
		{"empty_environment", map[string]string{key: ""}, fromFile},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Load(p, true, env(tc.vars))
			if err != nil || c.Telemetry.Endpoint != tc.want {
				t.Fatalf("endpoint %q, want %q, err %v", c.Telemetry.Endpoint, tc.want, err)
			}
		})
	}
	for _, endpoint := range []string{"localhost:4318", "ftp://x:4318", "http://", "http://:4318", "http://x:4318/?a=1", "http://x:4318/v1/metrics", "http://x/#frag", "http://x?", "https://x/%2F"} {
		if _, err := Load(p, true, env(map[string]string{key: endpoint})); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: got %v, want ErrInvalid", endpoint, err)
		}
	}
	if _, err := Load(write(t, "telemetry: {endpont: x}"), true, env(nil)); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "field endpont not found") {
		t.Fatalf("unknown telemetry key: %v", err)
	}
	for _, endpoint := range []string{"https://user@collector.invalid", "https://user:example-password@collector.invalid"} {
		if _, err := Load(p, true, env(map[string]string{key: endpoint})); !errors.Is(err, ErrInvalid) ||
			!strings.Contains(err.Error(), "user information") || strings.Contains(err.Error(), endpoint) {
			t.Fatalf("expected a validation error that omits the URL, got %v", err)
		}
	}
}
