package store

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/branding/api"
	"github.com/weaveplatform/spaceweave/internal/branding/core"
	"github.com/weaveplatform/spaceweave/internal/platform/blob"
	"github.com/weaveplatform/spaceweave/internal/platform/blob/fs"
)

const svgLogo = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10"/></svg>`

var pngLogo = "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 32)

func configured() *api.Brand {
	return &api.Brand{
		Name: "Acme Spaces",
		Themes: []api.Theme{{
			ID: "acme-light", Title: "Acme light", Mode: api.Light,
			Tokens: map[string]string{"accent": "#0a7d5a"},
		}},
		DefaultLight: "acme-light",
	}
}

func newStore(t *testing.T, brand *api.Brand, editable bool) (*Store, blob.Store, string) {
	t.Helper()
	dir := t.TempDir()
	blobs, err := fs.New(filepath.Join(dir, "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(dir, blobs, brand, editable)
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) }
	return s, blobs, dir
}

func get(t *testing.T, s *Store) api.Settings {
	t.Helper()
	st, err := s.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func read(t *testing.T, r io.ReadSeekCloser) string {
	t.Helper()
	defer r.Close() //nolint:errcheck // test
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestUnitBuiltinAndConfigured(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newStore(t, nil, true)
	if st := get(t, s); st.Source != api.Builtin || st.Brand.Name != "" || !st.Editable || st.Version == "" {
		t.Errorf("builtin %+v", st)
	}
	if _, _, err := s.Logo(ctx, api.LogoFull); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("builtin logo: %v", err)
	}
	s, _, _ = newStore(t, configured(), false)
	st := get(t, s)
	if st.Source != api.Config || st.Brand.Name != "Acme Spaces" || st.Editable {
		t.Errorf("configured %+v", st)
	}
	css, err := s.CSS(ctx)
	if err != nil || !strings.Contains(string(css), `:root[data-theme-name="acme-light"]`) {
		t.Errorf("css %s %v", css, err)
	}
	bad := configured()
	bad.Themes[0].Tokens["accent"] = "red"
	if _, err := New(t.TempDir(), nil, bad, true); !errors.Is(err, api.ErrInvalid) {
		t.Errorf("invalid configured brand: %v", err)
	}
}

func TestUnitSaveAndReset(t *testing.T) {
	ctx := context.Background()
	s, _, dir := newStore(t, configured(), true)
	base := get(t, s)
	edited := *configured()
	edited.Name, edited.Tagline = "Acme Workplace", "Plans for everyone"
	st, err := s.Save(ctx, base.Version, edited)
	if err != nil {
		t.Fatal(err)
	}
	if st.Source != api.Edited || st.Brand.Name != "Acme Workplace" || st.Version == base.Version {
		t.Errorf("saved %+v", st)
	}
	data, err := os.ReadFile(filepath.Join(dir, EditFile))
	if err != nil || !strings.Contains(string(data), `"savedAt": "2026-11-30T12:00:00Z"`) {
		t.Errorf("edit file %s %v", data, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".branding-*.tmp")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
	// The version it was based on is gone now.
	if _, err := s.Save(ctx, base.Version, edited); !errors.Is(err, api.ErrStale) {
		t.Errorf("stale save: %v", err)
	}
	invalid := edited
	invalid.Support = &api.Support{URL: "ftp://x"}
	if _, err := s.Save(ctx, st.Version, invalid); !errors.Is(err, api.ErrInvalid) {
		t.Errorf("invalid save: %v", err)
	}
	if get(t, s).Brand.Name != "Acme Workplace" {
		t.Error("a refused save changed the brand")
	}
	st, err = s.Reset(ctx)
	if err != nil || st.Source != api.Config || st.Brand.Name != "Acme Spaces" {
		t.Errorf("reset %+v %v", st, err)
	}
	if _, err := s.Reset(ctx); err != nil {
		t.Errorf("reset twice: %v", err)
	}
}

func TestUnitLogos(t *testing.T) {
	ctx := context.Background()
	s, blobs, _ := newStore(t, nil, true)
	st, err := s.PutLogo(ctx, get(t, s).Version, api.LogoIcon, strings.NewReader(svgLogo))
	if err != nil {
		t.Fatal(err)
	}
	icon := st.Brand.Logos[api.LogoIcon]
	if icon.Type != "image/svg+xml" || icon.Size != int64(len(svgLogo)) || len(icon.SHA256) != 64 || st.Source != api.Edited {
		t.Fatalf("icon %+v %s", icon, st.Source)
	}
	// The favicon slot falls back to the icon.
	r, l, err := s.Logo(ctx, api.Favicon)
	if err != nil || l != icon || read(t, r) != svgLogo {
		t.Errorf("favicon from icon: %+v %v", l, err)
	}
	st, err = s.PutLogo(ctx, st.Version, api.LogoFull, strings.NewReader(pngLogo))
	if err != nil {
		t.Fatal(err)
	}
	full := st.Brand.Logos[api.LogoFull]
	r, l, err = s.Asset(ctx, full.SHA256)
	if err != nil || l.Type != "image/png" || read(t, r) != pngLogo {
		t.Errorf("asset %+v %v", l, err)
	}
	// Saving the identity keeps the logos.
	st, err = s.Save(ctx, st.Version, api.Brand{Name: "Logo keeper"})
	if err != nil || len(st.Brand.Logos) != 2 {
		t.Errorf("save dropped logos: %+v %v", st.Brand.Logos, err)
	}
	// Only the brand's own logos are served: no other blob, even a stored one.
	if _, err := Upload(ctx, blobs, strings.NewReader(svgLogo+" ")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Asset(ctx, strings.Repeat("0", 64)); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("unknown asset: %v", err)
	}
	st, err = s.RemoveLogo(ctx, st.Version, api.LogoIcon)
	if err != nil || len(st.Brand.Logos) != 1 {
		t.Fatalf("remove icon: %+v %v", st.Brand.Logos, err)
	}
	if _, _, err := s.Logo(ctx, api.Favicon); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("favicon with no icon: %v", err)
	}
	st, err = s.RemoveLogo(ctx, st.Version, api.LogoFull)
	if err != nil || st.Brand.Logos != nil {
		t.Errorf("remove last: %+v %v", st.Brand.Logos, err)
	}
	if _, err := s.RemoveLogo(ctx, st.Version, api.LogoFull); err != nil {
		t.Errorf("remove an empty slot: %v", err)
	}
	// A logo missing from the blob store is not found, not a server fault.
	st, err = s.PutLogo(ctx, get(t, s).Version, api.LogoFull, strings.NewReader(pngLogo))
	if err != nil {
		t.Fatal(err)
	}
	if err := blobs.Delete(ctx, st.Brand.Logos[api.LogoFull].SHA256); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Logo(ctx, api.LogoFull); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("missing blob: %v", err)
	}
}

func TestUnitLogoChecks(t *testing.T) {
	ctx := context.Background()
	s, blobs, _ := newStore(t, nil, true)
	v := get(t, s).Version
	if _, err := s.PutLogo(ctx, v, api.LogoFull, strings.NewReader("GIF89a")); !errors.Is(err, api.ErrInvalid) {
		t.Errorf("gif: %v", err)
	}
	if _, err := s.PutLogo(ctx, v, api.LogoFull, strings.NewReader("")); !errors.Is(err, api.ErrInvalid) {
		t.Errorf("empty: %v", err)
	}
	huge := strings.NewReader(pngLogo + strings.Repeat("x", core.MaxLogo))
	if _, err := s.PutLogo(ctx, v, api.LogoFull, huge); !errors.Is(err, api.ErrTooLarge) {
		t.Errorf("too large: %v", err)
	}
	if _, err := s.PutLogo(ctx, "old", api.LogoFull, strings.NewReader(pngLogo)); !errors.Is(err, api.ErrStale) {
		t.Errorf("stale: %v", err)
	}
	if _, err := s.PutLogo(ctx, v, api.LogoFull, failingReader{}); err == nil {
		t.Error("a failed read stored a logo")
	}
	if _, err := Upload(ctx, brokenBlobs{Store: blobs}, strings.NewReader(pngLogo)); err == nil {
		t.Error("a failed upload stored a logo")
	}
	for _, mode := range []string{"append", "commit"} {
		if _, err := Upload(ctx, brokenBlobs{Store: blobs, fail: mode}, strings.NewReader(pngLogo)); err == nil {
			t.Errorf("a failed %s stored a logo", mode)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "logo.svg")
	if err := os.WriteFile(path, []byte(svgLogo), 0o600); err != nil {
		t.Fatal(err)
	}
	if l, err := ImportLogo(ctx, blobs, path); err != nil || l.Type != "image/svg+xml" {
		t.Errorf("import: %+v %v", l, err)
	}
	if _, err := ImportLogo(ctx, blobs, filepath.Join(dir, "missing.svg")); err == nil {
		t.Error("imported a missing file")
	}
	if err := os.WriteFile(path, []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportLogo(ctx, blobs, path); !errors.Is(err, api.ErrInvalid) {
		t.Errorf("import text: %v", err)
	}
}

func TestUnitNotEditable(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newStore(t, configured(), false)
	v := get(t, s).Version
	for name, err := range map[string]error{
		"save":   func() error { _, err := s.Save(ctx, v, api.Brand{}); return err }(),
		"logo":   func() error { _, err := s.PutLogo(ctx, v, api.LogoFull, strings.NewReader(pngLogo)); return err }(),
		"remove": func() error { _, err := s.RemoveLogo(ctx, v, api.LogoFull); return err }(),
		"reset":  func() error { _, err := s.Reset(ctx); return err }(),
	} {
		if !errors.Is(err, api.ErrNotEditable) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestUnitBrokenEditFile(t *testing.T) {
	ctx := context.Background()
	for name, content := range map[string]string{
		"not json":      "{",
		"invalid brand": `{"brand": {"themes": [{"id": "x", "title": "x", "mode": "sepia"}]}}`,
	} {
		s, _, dir := newStore(t, configured(), true)
		if err := os.WriteFile(filepath.Join(dir, EditFile), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Get(ctx); err == nil {
			t.Errorf("%s: read as a brand", name)
		}
		if _, err := s.CSS(ctx); err == nil {
			t.Errorf("%s: css", name)
		}
		for _, f := range []func() error{
			func() error { _, _, err := s.Logo(ctx, api.LogoFull); return err },
			func() error { _, _, err := s.Asset(ctx, strings.Repeat("a", 64)); return err },
			func() error { _, err := s.Save(ctx, "x", api.Brand{}); return err },
		} {
			if err := f(); err == nil || errors.Is(err, api.ErrNotFound) || errors.Is(err, api.ErrStale) {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	// An edit file that can't be read (a directory in its place) is an
	// error too, and so is saving where the file can't be written.
	s, _, dir := newStore(t, nil, true)
	if err := os.Mkdir(filepath.Join(dir, EditFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx); err == nil {
		t.Error("read a directory as the brand")
	}
	gone, _, _ := newStore(t, nil, true)
	gone.path = filepath.Join(t.TempDir(), "missing", EditFile)
	if _, err := gone.Save(ctx, get(t, gone).Version, api.Brand{Name: "x"}); err == nil {
		t.Error("saved into a missing folder")
	}
	if err := writeFile(filepath.Join(dir, EditFile), []byte("{}")); err == nil {
		t.Error("replaced a directory")
	}
	if err := os.WriteFile(filepath.Join(dir, EditFile, "kept"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reset(ctx); err == nil {
		t.Error("reset removed a non-empty directory")
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

// brokenBlobs fails an upload at the step named.
type brokenBlobs struct {
	blob.Store
	fail string
}

func (b brokenBlobs) BeginUpload(ctx context.Context, opts ...blob.UploadOption) (blob.Upload, error) {
	if b.fail == "" {
		return nil, errors.New("store offline")
	}
	up, err := b.Store.BeginUpload(ctx, opts...)
	return brokenUpload{Upload: up, fail: b.fail}, err
}

type brokenUpload struct {
	blob.Upload
	fail string
}

func (u brokenUpload) Append(ctx context.Context, r io.Reader) (int64, error) {
	if u.fail == "append" {
		return 0, errors.New("disk full")
	}
	return u.Upload.Append(ctx, r)
}

func (u brokenUpload) Commit(ctx context.Context, want blob.Digests) (blob.Info, error) {
	if u.fail == "commit" {
		return blob.Info{}, errors.New("digest mismatch")
	}
	return u.Upload.Commit(ctx, want)
}
