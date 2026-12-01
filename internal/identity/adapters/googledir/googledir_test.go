package googledir_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/identity"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/googledir"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/googledir/googledirtest"
)

var _ identity.Directory = (*googledir.Reader)(nil)

func start(t *testing.T) (*googledirtest.Directory, *googledir.Reader) {
	t.Helper()
	d, err := googledirtest.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d, googledir.New(googledir.Options{Endpoint: d.URL + "/"})
}

func TestUnitGroupsComeFromTheDirectory(t *testing.T) {
	d, r := start(t)
	d.Member("pat@example.com", "Editors@Example.com", "all@example.com", "design@example.com")
	d.Pages(2)
	got, err := r.Groups(t.Context(), d.Key, "pat@example.com")
	if err != nil || !slices.Equal(got, []string{"editors@example.com", "all@example.com", "design@example.com"}) {
		t.Fatalf("groups %v: %v", got, err)
	}
	// Someone in no groups is in none, not unknown.
	if got, err := r.Groups(t.Context(), d.Key, "kim@example.com"); err != nil || len(got) != 0 {
		t.Fatalf("no groups %v: %v", got, err)
	}
	// An address can't break out of the query.
	if _, err := r.Groups(t.Context(), d.Key, `o'brien\@example.com`); err != nil {
		t.Fatalf("quoted: %v", err)
	}
	if err := r.Check(t.Context(), d.Key); err != nil {
		t.Fatalf("check: %v", err)
	}
	if d.Searches != 5 {
		t.Fatalf("searches %d", d.Searches)
	}
}

func TestUnitTheDirectoryRefuses(t *testing.T) {
	d, r := start(t)
	d.Forbid(true)
	if _, err := r.Groups(t.Context(), d.Key, "pat@example.com"); !errors.Is(err, googledir.ErrDirectory) ||
		!strings.Contains(err.Error(), "Groups Admin") {
		t.Fatalf("forbidden: %v", err)
	}
	d.Forbid(false)
	if _, err := r.Groups(t.Context(), `{"type":"authorized_user"}`, "pat@example.com"); !errors.Is(err, googledir.ErrDirectory) {
		t.Fatalf("not a service account key: %v", err)
	}
	// A key the token endpoint doesn't know.
	other, err := googledirtest.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	stranger := strings.Replace(other.Key, other.URL, d.URL, 1)
	if _, err := r.Groups(t.Context(), stranger, "pat@example.com"); !errors.Is(err, googledir.ErrDirectory) ||
		!strings.Contains(err.Error(), "no token") {
		t.Fatalf("unknown key: %v", err)
	}
	// Without a key, the server's own credentials, which this test
	// machine is made not to have.
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", t.TempDir()+"/missing.json")
	if _, err := r.Groups(t.Context(), "", "pat@example.com"); !errors.Is(err, googledir.ErrDirectory) {
		t.Fatalf("no credentials: %v", err)
	}
	broken := googledir.New(googledir.Options{Endpoint: "http://127.0.0.1:1"})
	if _, err := broken.Groups(t.Context(), d.Key, "pat@example.com"); !errors.Is(err, googledir.ErrDirectory) {
		t.Fatalf("unreachable: %v", err)
	}
	notJSON := googledir.New(googledir.Options{Endpoint: d.URL + "/token?"})
	if _, err := notJSON.Groups(t.Context(), d.Key, "pat@example.com"); !errors.Is(err, googledir.ErrDirectory) {
		t.Fatalf("a wrong endpoint: %v", err)
	}
	if googledir.New(googledir.Options{}) == nil {
		t.Fatal("defaults")
	}
}
