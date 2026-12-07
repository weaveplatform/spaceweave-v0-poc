package catalog

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
)

func TestUnitDeleteAnApprovedPlan(t *testing.T) {
	s, dir := open(t)
	s.Inbox = t.TempDir()
	drawing := filepath.Join(s.Inbox, "office.png")
	if err := os.WriteFile(drawing, []byte("pixels"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, _, err := s.Ingest(drawing)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := s.Ingest(image(t, "other.png", "other"))
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []Status{Tracing, Draft, Approved} {
		if err := s.Transition(t.Context(), e.ID, to, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Delete(e.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(e.ID); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("the entry remains: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, e.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the plan's folder remains")
	}
	if _, err := os.Stat(drawing); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the inbox drawing would import the plan again on the next start")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".deleted-*")); len(left) != 0 {
		t.Fatalf("trash left behind: %v", left)
	}
	if plans, _ := s.List(); len(plans) != 1 || plans[0].ID != other.ID {
		t.Fatalf("other plans must stay: %+v", plans)
	}
	if err := s.Delete(e.ID); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("deleting twice: %v", err)
	}
	// The same drawing can be imported afresh.
	if _, created, err := s.Ingest(image(t, "office.png", "pixels")); err != nil || !created {
		t.Fatalf("re-import: %v %v", created, err)
	}
}

func TestUnitDeleteKeepsWhatIsNotThePlans(t *testing.T) {
	s, dir := open(t)
	s.Inbox = t.TempDir()
	drawing := filepath.Join(s.Inbox, "office.png")
	if err := os.WriteFile(drawing, []byte("pixels"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, _, err := s.Ingest(drawing)
	if err != nil {
		t.Fatal(err)
	}
	// Another drawing under the same name has been dropped in since.
	if err := os.WriteFile(drawing, []byte("a newer drawing"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A plan being traced is the worker's until it finishes.
	if err := s.Transition(t.Context(), e.ID, Tracing, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(e.ID); !errors.Is(err, api.ErrTransition) {
		t.Fatalf("tracing: %v", err)
	}
	if err := s.Transition(t.Context(), e.ID, Failed, nil); err != nil {
		t.Fatal(err)
	}
	// An entry whose folder is already gone is still deleted.
	if err := os.RemoveAll(filepath.Join(dir, e.ID)); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(e.ID); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(drawing); err != nil || string(b) != "a newer drawing" { //nolint:gosec // test folder
		t.Fatalf("another drawing of the same name was removed: %v", err)
	}
}

func TestUnitDeleteFailures(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not stop removals on Windows")
	}
	s, dir := open(t)
	s.Inbox = t.TempDir()
	drawing := filepath.Join(s.Inbox, "office.png")
	if err := os.WriteFile(drawing, []byte("pixels"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, _, err := s.Ingest(drawing)
	if err != nil {
		t.Fatal(err)
	}
	restore := func(path string) { _ = os.Chmod(path, 0o750) } //nolint:gosec // test folder
	// An inbox the server cannot change: nothing is deleted.
	if err := os.Chmod(s.Inbox, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(e.ID); err == nil {
		t.Fatal("an inbox drawing that cannot be removed must stop the delete")
	}
	restore(s.Inbox)
	if _, err := s.Get(e.ID); err != nil {
		t.Fatal("a failed delete removed the entry")
	}
	// A plan folder that cannot be moved aside: nothing is deleted.
	if err := os.Remove(drawing); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	err = s.Delete(e.ID)
	restore(dir)
	if err == nil {
		t.Fatal("a folder that cannot be moved must stop the delete")
	}
	if _, err := os.Stat(filepath.Join(dir, e.ID)); err != nil {
		t.Fatalf("a failed delete removed the folder: %v", err)
	}
}
