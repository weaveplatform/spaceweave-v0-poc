// Package catalog owns the tracer's output directory: catalog.json, which
// the microsite polls to fill its plan picker, and one directory per plan
// holding the source image, the trace, the plan and the tracer's evidence.
//
// The daemon and the `spaceweave plans` commands are separate processes that
// both edit catalog.json, so every change is a read-modify-write under a lock
// file, written to a temporary file and renamed into place so the site never
// reads half a file.
package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	"github.com/weaveplatform/spaceweave/internal/floorplans/core"
	"github.com/weaveplatform/spaceweave/internal/floorplans/processing/convert"
)

// Value aliases preserve compatibility for the local catalogue's existing callers.
// Public consumers depend on floorplans/api rather than this adapter.
type (
	Status   = api.Status
	Entry    = api.Entry
	File     = api.File
	Scale    = api.Scale
	Progress = api.Progress
	Action   = api.Action
)

const (
	Queued           = api.Queued
	Converting       = api.Converting
	Tracing          = api.Tracing
	Draft            = api.Draft
	Approved         = api.Approved
	Failed           = api.Failed
	RoleArchitecture = api.RoleArchitecture
	RoleSpaces       = api.RoleSpaces
	RoleReference    = api.RoleReference
	Approve          = api.Approve
	Reject           = api.Reject
	Retry            = api.Retry
	Retrace          = api.Retrace
	filesDir         = "files"
)

var (
	ErrNotFound   = api.ErrNotFound
	ErrTransition = api.ErrTransition
	ErrLocked     = api.ErrLocked
	ErrFormat     = api.ErrFormat
	ErrRole       = api.ErrRole
	ErrPackage    = api.ErrPackage
	ErrPrimary    = api.ErrPrimary
	ErrAction     = api.ErrAction
)

// migrate gives old entries their primary file without changing the file format.
func migrate(e *Entry) {
	if len(e.Files) == 0 && e.Upload != "" {
		e.Files = []File{e.Primary()}
	}
}

// Catalog is catalog.json.
type Catalog struct {
	Version int     `json:"version"`
	Plans   []Entry `json:"plans"`
}

func (c *Catalog) find(id string) (*Entry, error) {
	for i := range c.Plans {
		if c.Plans[i].ID == id {
			return &c.Plans[i], nil
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
}

// Store is the output directory.
type Store struct {
	Dir string
	Now func() time.Time
	// LockWait bounds how long an update waits for another process; a lock
	// file older than LockStale is assumed to belong to a crashed process.
	LockWait, LockStale time.Duration
	// Inbox is the folder drawings are dropped into, when there is one.
	// Deleting a plan removes its drawing from there too, or the next start
	// would import it again.
	Inbox string

	mu     sync.Mutex
	events Events
}

// Open prepares the output directory.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create output directory: %w", err)
	}
	return &Store{
		Dir:       dir,
		Now:       time.Now,
		LockWait:  10 * time.Second,
		LockStale: 30 * time.Second,
	}, nil
}

func (s *Store) path() string { return filepath.Join(s.Dir, "catalog.json") }

// PlanDir is the directory holding one plan's files.
func (s *Store) PlanDir(id string) string { return filepath.Join(s.Dir, id) }

// Load reads the catalogue; a missing file is an empty catalogue.
func (s *Store) Load() (*Catalog, error) {
	b, err := readFile(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return &Catalog{Version: 1, Plans: []Entry{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read catalog: %w", err)
	}
	var c Catalog
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", s.path(), err)
	}
	if c.Plans == nil {
		c.Plans = []Entry{}
	}
	for i := range c.Plans {
		migrate(&c.Plans[i])
	}
	return &c, nil
}

// List returns the plan entries without exposing the on-disk catalogue envelope.
func (s *Store) List() ([]Entry, error) {
	c, err := s.Load()
	if err != nil {
		return nil, err
	}
	return c.Plans, nil
}

var _ api.Service = (*Store)(nil)

// Get returns one entry.
func (s *Store) Get(id string) (Entry, error) {
	c, err := s.Load()
	if err != nil {
		return Entry{}, err
	}
	e, err := c.find(id)
	if err != nil {
		return Entry{}, err
	}
	return *e, nil
}

// Update applies fn to the catalogue and saves it, holding the lock
// throughout. Nothing is written if fn fails.
func (s *Store) Update(fn func(*Catalog) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()

	c, err := s.Load()
	if err != nil {
		return err
	}
	if err := fn(c); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return fmt.Errorf("encode catalog: %w", err)
	}
	return WriteFile(s.path(), append(b, '\n'))
}

// lock takes the cross-process lock file.
func (s *Store) lock() (func(), error) {
	path := filepath.Join(s.Dir, "catalog.lock")
	deadline := s.Now().Add(s.LockWait)
	for {
		f, err := os.OpenFile(
			path,
			os.O_CREATE|os.O_EXCL|os.O_WRONLY,
			0o600,
		) //nolint:gosec // fixed name in our own directory
		if err == nil {
			_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
			_ = f.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("lock catalog: %w", err)
		}
		if info, statErr := os.Stat(
			path,
		); statErr == nil &&
			s.Now().Sub(info.ModTime()) > s.LockStale {
			_ = os.Remove(path)
			continue
		}
		if s.Now().After(deadline) {
			return nil, ErrLocked
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Transition moves a plan to a new status, applying mutate to the entry in
// the same locked update.
func (s *Store) Transition(ctx context.Context, id string, to Status, mutate func(*Entry)) error {
	var (
		was Status
		now Entry
	)
	err := s.Update(func(c *Catalog) error {
		e, err := c.find(id)
		if err != nil {
			return err
		}
		was = e.Status
		if err := core.Transition(e, to, s.Now); err != nil {
			return err //nolint:wrapcheck // lifecycle errors identify the plan
		}
		if mutate != nil {
			mutate(e)
		}
		now = *e
		return nil
	})
	if err == nil && was != to {
		d := planMoved(now, was)
		d.Error = now.Error
		s.publish(ctx, api.TransitionEvent(to), d)
	}
	return err
}

// Claim takes the oldest queued plan and marks it converting, if it is a
// drawing not yet converted, or tracing. ok is false when the queue is empty.
func (s *Store) Claim(ctx context.Context) (Entry, bool, error) {
	var claimed Entry
	found := false
	err := s.Update(func(c *Catalog) error {
		var oldest *Entry
		for i := range c.Plans {
			e := &c.Plans[i]
			if e.Status == Queued && (oldest == nil || e.UpdatedAt.Before(oldest.UpdatedAt)) {
				oldest = e
			}
		}
		if oldest == nil {
			return nil
		}
		oldest.Status = Tracing
		if oldest.Source == "" {
			oldest.Status = Converting
		}
		oldest.Attempts++
		oldest.UpdatedAt = s.Now().UTC()
		claimed, found = *oldest, true
		return nil
	})
	if err == nil && found {
		s.publish(ctx, api.TransitionEvent(claimed.Status), planMoved(claimed, Queued))
	}
	return claimed, found, err
}

// SetProgress records how far a trace has got. It does nothing once the plan
// has left tracing, so a late update can't resurrect a finished run's progress.
func (s *Store) SetProgress(id string, p Progress) error {
	return s.Update(func(c *Catalog) error {
		e, err := c.find(id)
		if err != nil {
			return err
		}
		if e.Status == Tracing {
			e.Progress = &p
		}
		return nil
	})
}

// Review applies a reviewer's action and returns the status the plan had and
// the entry as it is now. A rejection's note goes to the next attempt.
func (s *Store) Review(id string, a Action, note string) (Status, Entry, error) {
	return s.review(context.Background(), id, a, note)
}

func (s *Store) review(ctx context.Context, id string, a Action, note string) (Status, Entry, error) {
	if err := core.ValidateAction(a); err != nil {
		return "", Entry{}, err //nolint:wrapcheck // preserve the lifecycle error
	}
	var was Status
	var now Entry
	err := s.Update(func(c *Catalog) error {
		e, err := c.find(id)
		if err != nil {
			return err
		}
		was = e.Status
		if err := core.Review(e, a, note, s.Now); err != nil {
			was = ""
			return err //nolint:wrapcheck // lifecycle errors identify the plan
		}
		now = *e
		return nil
	})
	if err == nil {
		d := planMoved(now, was)
		if a == Reject {
			d.Note = note
		}
		s.publish(ctx, api.ReviewEvent(a), d)
	}
	return was, now, err
}

// Converted records a drawing's conversion and moves it on to tracing.
func (s *Store) Converted(ctx context.Context, id, source, drawing string, scale *Scale) (Entry, error) {
	var now Entry
	err := s.Transition(ctx, id, Tracing, func(e *Entry) {
		e.Source, e.Drawing, e.Scale = source, drawing, scale
		now = *e
	})
	return now, err
}

// Recover requeues plans left converting or tracing by a worker that stopped
// mid-run, so they aren't stuck forever. Call it before starting workers.
func (s *Store) Recover(ctx context.Context) (int, error) {
	var requeued []api.PlanEvent
	err := s.Update(func(c *Catalog) error {
		requeued = nil
		for i := range c.Plans {
			if st := c.Plans[i].Status; st == Tracing || st == Converting {
				c.Plans[i].Status = Queued
				c.Plans[i].UpdatedAt = s.Now().UTC()
				c.Plans[i].Progress = nil
				requeued = append(requeued, planMoved(c.Plans[i], st))
			}
		}
		return nil
	})
	if err == nil {
		for _, d := range requeued {
			s.publish(ctx, api.EventPlanRequeued, d)
		}
	}
	return len(requeued), err
}

// Ingest adds an image or drawing to the queue: it hashes the file, and
// unless an entry with the same content exists, copies it into a new plan
// directory. created is false for a duplicate, with the existing entry
// returned. The file's format comes from its name; callers check that the
// content agrees (convert.Check) before ingesting.
func (s *Store) Ingest(path string) (Entry, bool, error) {
	return s.ingest(context.Background(), path)
}

func (s *Store) ingest(ctx context.Context, path string) (Entry, bool, error) {
	format, ok := convert.ByExt(path)
	if !ok {
		return Entry{}, false, fmt.Errorf("%w: %s", ErrFormat, filepath.Base(path))
	}
	sum, err := hashFile(path)
	if err != nil {
		return Entry{}, false, err
	}
	var entry Entry
	created := false
	err = s.Update(func(c *Catalog) error {
		for _, e := range c.Plans {
			if e.SHA256 == sum {
				entry = e
				return nil
			}
		}
		base := filepath.Base(path)
		ext := strings.ToLower(filepath.Ext(base))
		id := Slug(strings.TrimSuffix(base, filepath.Ext(base))) + "-" + sum[:6]
		dir := s.PlanDir(id)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("create plan directory: %w", err)
		}
		// An image is traced as it is; a drawing keeps its original beside
		// the image converted from it.
		upload, source := "source"+ext, "source"+ext
		if format.Drawing {
			upload, source = "original"+ext, ""
		}
		if err := copyFile(path, filepath.Join(dir, upload)); err != nil {
			return err
		}
		now := s.Now().UTC()
		entry = Entry{
			ID:        id,
			Title:     Title(base),
			Status:    Queued,
			Source:    source,
			Upload:    upload,
			Format:    format.ID,
			Original:  base,
			SHA256:    sum,
			CreatedAt: now,
			UpdatedAt: now,
		}
		migrate(&entry)
		c.Plans = append(c.Plans, entry)
		created = true
		return nil
	})
	if err == nil && created {
		s.publish(ctx, api.EventPlanUploaded, api.PlanEvent{Plan: entry.ID, Title: entry.Original, Status: entry.Status})
	}
	return entry, created, err
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path) //nolint:gosec // inbox files are the input
	if err != nil {
		return "", fmt.Errorf("hash plan: %w", err) // the *PathError names the path
	}
	defer f.Close() //nolint:errcheck // read-only
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFile(from, to string) error {
	b, err := os.ReadFile(from) //nolint:gosec // inbox files are the input
	if err != nil {
		return fmt.Errorf("read %s: %w", from, err)
	}
	return WriteFile(to, b)
}

// WriteFile writes data to path via a temporary file and a rename, so a
// reader sees the old content or the new, never a partial file.
func WriteFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // gone after a successful rename
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// Slug makes a file name safe for a URL path segment.
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		switch {
		case ok:
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.TrimRight(b.String(), "-")
	if len(s) > 40 {
		s = strings.TrimRight(s[:40], "-")
	}
	if s == "" {
		return "plan"
	}
	return s
}

// Title is a readable first guess at a plan's name from its file name; the
// tracer replaces it with what the drawing says.
func Title(file string) string {
	base := strings.TrimSuffix(file, filepath.Ext(file))
	words := strings.FieldsFunc(
		base,
		func(r rune) bool { return r == '-' || r == '_' || r == ' ' || r == '.' },
	)
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	if len(words) == 0 {
		return "Untitled plan"
	}
	return strings.Join(words, " ")
}
