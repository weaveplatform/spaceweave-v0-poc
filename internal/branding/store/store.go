// Package store keeps the brand: the configured one it was given, the
// operators' edit in a file beside the plans, and the logos in the blob
// store. It implements api.Service and api.Editor.
package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/weaveplatform/spaceweave/internal/branding/api"
	"github.com/weaveplatform/spaceweave/internal/branding/core"
	"github.com/weaveplatform/spaceweave/internal/platform/blob"
)

// EditFile is the operators' brand, in the output folder. The leading dot
// keeps the portal from serving it as a file (portal.go refuses dotfiles);
// the page reads the brand through the API instead.
const EditFile = ".branding.json"

// Store is the brand's storage. One Store per output folder: the lock that
// serialises edits is in memory.
type Store struct {
	path       string
	blobs      blob.Store
	configured *api.Brand
	editable   bool
	now        func() time.Time
	mu         sync.Mutex
}

var (
	_ api.Service = (*Store)(nil)
	_ api.Editor  = (*Store)(nil)
)

// edit is EditFile's content.
type edit struct {
	Brand   api.Brand `json:"brand"`
	SavedAt time.Time `json:"savedAt"`
}

// New keeps the brand for the output folder dir. configured is the brand
// the configuration sets, nil for none; it must already be valid, with its
// logos imported (ImportLogo). editable lets operators change it.
func New(dir string, blobs blob.Store, configured *api.Brand, editable bool) (*Store, error) {
	if configured != nil {
		if err := core.Validate(*configured); err != nil {
			return nil, fmt.Errorf("configured brand: %w", err)
		}
	}
	return &Store{
		path: filepath.Join(dir, EditFile), blobs: blobs, configured: configured, editable: editable,
		now: time.Now,
	}, nil
}

// Get is the brand in force.
func (s *Store) Get(context.Context) (api.Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings()
}

func (s *Store) settings() (api.Settings, error) {
	edited, err := s.readEdit()
	if err != nil {
		return api.Settings{}, err
	}
	b, src := core.Resolve(s.configured, edited)
	return api.Settings{Brand: b, Source: src, Editable: s.editable, Version: core.Version(b, src, s.editable)}, nil
}

// readEdit is the operators' brand, nil when there is none. A file
// that doesn't hold a valid brand is an error, not ignored: the brand people
// see would otherwise change back without anyone saying so.
func (s *Store) readEdit() (*api.Brand, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil //nolint:nilnil // no edit is the usual state, not a failure
	}
	if err != nil {
		return nil, fmt.Errorf("read the edited brand: %w", err)
	}
	var e edit
	if err := json.Unmarshal(data, &e); err != nil {
		return nil, fmt.Errorf("read the edited brand %s: %w", s.path, err)
	}
	if err := core.Validate(e.Brand); err != nil {
		return nil, fmt.Errorf("the edited brand %s: %w", s.path, err)
	}
	return &e.Brand, nil
}

// CSS is the stylesheet for the brand in force.
func (s *Store) CSS(ctx context.Context) ([]byte, error) {
	st, err := s.Get(ctx)
	if err != nil {
		return nil, err
	}
	return core.RenderCSS(st.Brand), nil
}

// Logo opens a slot's logo; the favicon slot falls back to the icon.
func (s *Store) Logo(ctx context.Context, kind api.LogoKind) (io.ReadSeekCloser, api.Logo, error) {
	st, err := s.Get(ctx)
	if err != nil {
		return nil, api.Logo{}, err
	}
	l, ok := st.Brand.Logos[kind]
	if !ok && kind == api.Favicon {
		l, ok = st.Brand.Logos[api.LogoIcon]
	}
	if !ok {
		return nil, api.Logo{}, api.ErrNotFound
	}
	return s.open(ctx, l)
}

// Asset opens one of the brand's logos by digest.
func (s *Store) Asset(ctx context.Context, sha256 string) (io.ReadSeekCloser, api.Logo, error) {
	st, err := s.Get(ctx)
	if err != nil {
		return nil, api.Logo{}, err
	}
	for _, k := range api.LogoKinds {
		if l, ok := st.Brand.Logos[k]; ok && l.SHA256 == sha256 {
			return s.open(ctx, l)
		}
	}
	return nil, api.Logo{}, api.ErrNotFound
}

func (s *Store) open(ctx context.Context, l api.Logo) (io.ReadSeekCloser, api.Logo, error) {
	r, _, err := s.blobs.Open(ctx, l.SHA256)
	if errors.Is(err, blob.ErrNotFound) {
		return nil, api.Logo{}, fmt.Errorf("%w: logo %s is missing from the blob store", api.ErrNotFound, l.SHA256)
	}
	if err != nil {
		return nil, api.Logo{}, fmt.Errorf("open logo: %w", err)
	}
	return r, l, nil
}

// Save replaces everything but the logos.
func (s *Store) Save(_ context.Context, basedOn string, b api.Brand) (api.Settings, error) {
	return s.change(basedOn, func(cur api.Brand) (api.Brand, error) {
		b.Logos = maps.Clone(cur.Logos)
		return b, nil
	})
}

// PutLogo stores a logo and puts it in its slot.
func (s *Store) PutLogo(ctx context.Context, basedOn string, kind api.LogoKind, r io.Reader) (api.Settings, error) {
	if err := s.writable(); err != nil {
		return api.Settings{}, err
	}
	l, err := Upload(ctx, s.blobs, r)
	if err != nil {
		return api.Settings{}, err
	}
	return s.change(basedOn, func(cur api.Brand) (api.Brand, error) {
		cur.Logos = maps.Clone(cur.Logos)
		if cur.Logos == nil {
			cur.Logos = map[api.LogoKind]api.Logo{}
		}
		cur.Logos[kind] = l
		return cur, nil
	})
}

// RemoveLogo empties a slot. An empty slot stays empty.
func (s *Store) RemoveLogo(_ context.Context, basedOn string, kind api.LogoKind) (api.Settings, error) {
	return s.change(basedOn, func(cur api.Brand) (api.Brand, error) {
		cur.Logos = maps.Clone(cur.Logos)
		delete(cur.Logos, kind)
		if len(cur.Logos) == 0 {
			cur.Logos = nil
		}
		return cur, nil
	})
}

// Reset drops the operators' edit. The logos it uploaded stay in the blob
// store, as any content-addressed blob does until a sweep.
func (s *Store) Reset(context.Context) (api.Settings, error) {
	if err := s.writable(); err != nil {
		return api.Settings{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(s.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return api.Settings{}, fmt.Errorf("reset the brand: %w", err)
	}
	return s.settings()
}

func (s *Store) writable() error {
	if !s.editable {
		return api.ErrNotEditable
	}
	return nil
}

// change applies fn to the brand in force, as of basedOn, and saves the
// result as the operators' brand. The first change copies the configured
// brand, which Reset returns to.
func (s *Store) change(basedOn string, fn func(api.Brand) (api.Brand, error)) (api.Settings, error) {
	if err := s.writable(); err != nil {
		return api.Settings{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.settings()
	if err != nil {
		return api.Settings{}, err
	}
	if basedOn != cur.Version {
		return api.Settings{}, api.ErrStale
	}
	next, err := fn(cur.Brand)
	if err != nil {
		return api.Settings{}, err
	}
	if err := core.Validate(next); err != nil {
		return api.Settings{}, err //nolint:wrapcheck // InvalidError lists the problems for the 422 as they are
	}
	data, err := json.MarshalIndent(edit{Brand: next, SavedAt: s.now().UTC()}, "", "  ")
	if err != nil {
		return api.Settings{}, fmt.Errorf("encode the brand: %w", err)
	}
	if err := writeFile(s.path, append(data, '\n')); err != nil {
		return api.Settings{}, err
	}
	return s.settings()
}

// writeFile replaces path in one step, so a reader sees the old brand or
// the new one, never part of either.
func writeFile(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".branding-*.tmp")
	if err != nil {
		return fmt.Errorf("save the brand: %w", err)
	}
	defer os.Remove(f.Name()) //nolint:errcheck // gone once renamed
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("save the brand: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("save the brand: %w", err)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("save the brand: %w", err)
	}
	return nil
}

// Upload checks an image is a logo (an allowed type, at most core.MaxLogo)
// and stores it.
func Upload(ctx context.Context, blobs blob.Store, r io.Reader) (api.Logo, error) {
	data, err := io.ReadAll(io.LimitReader(r, core.MaxLogo+1))
	if err != nil {
		return api.Logo{}, fmt.Errorf("read logo: %w", err)
	}
	if len(data) > core.MaxLogo {
		return api.Logo{}, fmt.Errorf("%w: a logo may be at most %d KiB", api.ErrTooLarge, core.MaxLogo>>10)
	}
	kind := core.Sniff(data[:min(len(data), 4096)])
	if kind == "" {
		return api.Logo{}, &api.InvalidError{Kind: api.ErrInvalid, Problems: []string{"a logo must be a PNG, WebP, ICO or SVG image"}}
	}
	up, err := blobs.BeginUpload(ctx)
	if err != nil {
		return api.Logo{}, fmt.Errorf("store logo: %w", err)
	}
	if _, err := up.Append(ctx, bytes.NewReader(data)); err != nil {
		_ = up.Abort(ctx)
		return api.Logo{}, fmt.Errorf("store logo: %w", err)
	}
	info, err := up.Commit(ctx, blob.Digests{})
	if err != nil {
		return api.Logo{}, fmt.Errorf("store logo: %w", err)
	}
	return api.Logo{SHA256: info.Digests.SHA256, Type: kind, Size: info.Size}, nil
}

// ImportLogo stores a logo from a file the configuration names.
func ImportLogo(ctx context.Context, blobs blob.Store, path string) (api.Logo, error) {
	f, err := os.Open(path) //nolint:gosec // the operator's own configuration names it
	if err != nil {
		return api.Logo{}, fmt.Errorf("logo %s: %w", path, err)
	}
	defer f.Close() //nolint:errcheck // read only
	l, err := Upload(ctx, blobs, f)
	if err != nil {
		return api.Logo{}, fmt.Errorf("logo %s: %w", path, err)
	}
	return l, nil
}
