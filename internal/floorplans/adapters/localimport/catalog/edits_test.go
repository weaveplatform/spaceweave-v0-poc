package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
)

// fakeValidator refuses a model whose furniture has an item at x < 0, as
// the real one refuses an item outside the outline, and records the models
// it was shown.
type fakeValidator struct {
	err  error
	seen [][]byte
}

func (v *fakeValidator) Validate(_ context.Context, model []byte) ([]string, error) {
	v.seen = append(v.seen, model)
	if v.err != nil {
		return nil, v.err
	}
	var m struct{ Furniture []api.Item }
	if err := json.Unmarshal(model, &m); err != nil {
		return nil, err
	}
	var problems []string
	for _, it := range m.Furniture {
		if it["x"].(float64) < 0 {
			problems = append(problems, it["id"].(string)+" pokes outside the outline")
		}
	}
	return problems, nil
}

const tracedModel = `{"title":"Box","width":10,"furniture":[{"id":"f-1","type":"desk","x":1,"y":1,"w":1.6,"d":0.8,"rot":0}]}`

// draft is a traced plan in review, as the worker leaves it.
func draft(t *testing.T) (Editor, *fakeValidator, Entry) {
	t.Helper()
	s, dir := open(t)
	e, _, err := s.Ingest(image(t, "a.png", "a"))
	if err != nil {
		t.Fatal(err)
	}
	for _, to := range []Status{Tracing, Draft} {
		if err := s.Transition(t.Context(), e.ID, to, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, e.ID, ModelFile), []byte(tracedModel+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	v := &fakeValidator{}
	e, _ = s.Get(e.ID)
	return Editor{Store: s, Validator: v}, v, e
}

func moved(x float64) []api.Item {
	return []api.Item{
		{"id": "f-1", "type": "desk", "x": x, "y": 1.0, "w": 1.6, "d": 0.8, "rot": 0.0},
		{"id": "e-1", "type": "locker", "x": 2.0, "y": 2.0},
	}
}

func readJSON(t *testing.T, path string, into any) {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // the test's own folder
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, into); err != nil {
		t.Fatal(err)
	}
}

func TestUnitSaveAndPublishAnEdit(t *testing.T) {
	ed, v, e := draft(t)
	ctx := t.Context()
	dir := ed.Store.PlanDir(e.ID)

	saved, err := ed.SaveEdit(ctx, e.ID, e.UpdatedAt, moved(3))
	if err != nil {
		t.Fatal(err)
	}
	if saved.Status != Draft || saved.EditDraft == nil || !saved.UpdatedAt.Equal(e.UpdatedAt) {
		t.Fatalf("a draft edit leaves the plan in review: %+v", saved)
	}
	var working editFile
	readJSON(t, filepath.Join(dir, EditFile), &working)
	if len(working.Furniture) != 2 || !working.BasedOn.Equal(e.UpdatedAt) {
		t.Fatalf("edit.json: %+v", working)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, ModelFile)); string(b) != tracedModel+"\n" { //nolint:gosec // test folder
		t.Fatalf("a draft must not touch the model: %s", b)
	}
	if !strings.Contains(string(v.seen[0]), `"title": "Box"`) {
		t.Fatalf("the validator sees the whole merged model: %s", v.seen[0])
	}
	if a, err := ed.Store.Artifact(e.ID, "edit"); err != nil {
		t.Fatalf("the working copy is served: %v", err)
	} else {
		_ = a.Reader.Close()
	}

	was, published, err := ed.PublishEdit(ctx, e.ID, e.UpdatedAt, moved(4))
	if err != nil {
		t.Fatal(err)
	}
	if was != Draft || published.Status != Approved || published.EditDraft != nil || published.EditedAt == nil {
		t.Fatalf("publishing approves: %s %+v", was, published)
	}
	var model struct {
		Title     string
		Furniture []api.Item
	}
	readJSON(t, filepath.Join(dir, ModelFile), &model)
	if model.Title != "Box" || len(model.Furniture) != 2 || model.Furniture[0]["x"] != 4.0 {
		t.Fatalf("the model is the edit merged into the trace: %+v", model)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, TracedFile)); string(b) != tracedModel+"\n" { //nolint:gosec // test folder
		t.Fatalf("the traced model is kept: %s", b)
	}
	if _, err := os.Stat(filepath.Join(dir, EditFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the working copy goes once published")
	}
	if _, err := ed.Store.Artifact(e.ID, "edit"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("no working copy is served after publishing: %v", err)
	}

	// A second publish keeps the first traced copy, not the first edit.
	if _, _, err := ed.PublishEdit(ctx, e.ID, published.UpdatedAt, moved(5)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, TracedFile)); string(b) != tracedModel+"\n" { //nolint:gosec // test folder
		t.Fatalf("a later publish replaced the traced model: %s", b)
	}
	a, err := ed.Store.Artifact(e.ID, "traced")
	if err != nil {
		t.Fatal(err)
	}
	_ = a.Reader.Close()

	// Sending it back forgets the edits, and the worker removes their files.
	if _, _, err := ed.Store.Review(e.ID, api.Reject, "move the lockers"); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.Store.Artifact(e.ID, "traced"); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("a queued plan's traced copy must not be served: %v", err)
	}
	if err := ed.Store.Forget(e.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, TracedFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Forget left the traced copy")
	}
	if err := ed.Store.Forget(e.ID); err != nil {
		t.Fatalf("forgetting twice: %v", err)
	}
}

func TestUnitDiscardAnEdit(t *testing.T) {
	ed, _, e := draft(t)
	if _, err := ed.SaveEdit(t.Context(), e.ID, e.UpdatedAt, moved(3)); err != nil {
		t.Fatal(err)
	}
	for range 2 { // a retried discard is harmless
		got, err := ed.DiscardEdit(t.Context(), e.ID)
		if err != nil || got.EditDraft != nil || got.Status != Draft {
			t.Fatalf("%+v %v", got, err)
		}
	}
	if _, err := os.Stat(filepath.Join(ed.Store.PlanDir(e.ID), EditFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the working copy is still there")
	}
	if _, err := ed.DiscardEdit(t.Context(), "nope"); !errors.Is(err, api.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestUnitEditsAreRefused(t *testing.T) {
	ed, v, e := draft(t)
	ctx := t.Context()
	at := e.UpdatedAt

	var invalid *api.EditError
	if _, err := ed.SaveEdit(ctx, e.ID, at, moved(-1)); !errors.As(err, &invalid) ||
		invalid.Problems[0] != "f-1 pokes outside the outline" {
		t.Fatalf("the validator's problems: %v", err)
	}
	if _, _, err := ed.PublishEdit(ctx, e.ID, at.Add(-time.Second), moved(3)); !errors.Is(err, api.ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	if _, err := ed.SaveEdit(ctx, "nope", at, moved(3)); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("missing plan: %v", err)
	}
	v.err = errors.New("node crashed")
	if _, _, err := ed.PublishEdit(ctx, e.ID, at, moved(3)); err == nil || errors.Is(err, api.ErrEdit) {
		t.Fatalf("a validator failure is not the reviewer's mistake: %v", err)
	}
	v.err = nil

	// A plan being traced has no model to edit yet.
	queued, _, err := ed.Store.Ingest(image(t, "b.png", "b"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ed.SaveEdit(ctx, queued.ID, queued.UpdatedAt, moved(3)); !errors.Is(err, api.ErrTransition) {
		t.Fatalf("no model: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ed.Store.PlanDir(queued.ID), ModelFile), []byte(tracedModel), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.SaveEdit(ctx, queued.ID, queued.UpdatedAt, moved(3)); !errors.Is(err, api.ErrTransition) {
		t.Fatalf("queued: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ed.Store.PlanDir(queued.ID), ModelFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ed.SaveEdit(ctx, queued.ID, queued.UpdatedAt, moved(3)); err == nil {
		t.Fatal("a corrupt model must fail")
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(filepath.Join(ed.Store.PlanDir(queued.ID), ModelFile), 0); err != nil {
			t.Fatal(err)
		}
		if _, err := ed.SaveEdit(ctx, queued.ID, queued.UpdatedAt, moved(3)); err == nil || errors.Is(err, api.ErrTransition) {
			t.Fatalf("an unreadable model: %v", err)
		}
	}
}

func TestUnitCheckItems(t *testing.T) {
	nan := 0.0
	nan /= nan
	problems := checkItems([]api.Item{
		{"type": "desk", "x": 1.0, "y": 1.0},
		{"id": "a", "type": "hovercraft", "x": 1.0, "y": 1.0},
		{"id": "a", "type": "desk", "x": nan, "y": "1"},
	})
	want := []string{
		"item 0: needs an id",
		`item a: type "hovercraft" is not a furniture type`,
		"item 2: id a is used twice",
		"item 2: x must be a number",
		"item 2: y must be a number",
	}
	if strings.Join(problems, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s", strings.Join(problems, "\n"))
	}
	if p := checkItems(make([]api.Item, MaxEditItems+1)); len(p) != 1 || !strings.Contains(p[0], "at most") {
		t.Fatal(p)
	}
}

func TestUnitEditWriteFailures(t *testing.T) {
	ed, _, e := draft(t)
	ctx := t.Context()
	if _, err := ed.SaveEdit(ctx, e.ID, e.UpdatedAt.Add(time.Second), moved(3)); !errors.Is(err, api.ErrStale) {
		t.Fatalf("a stale draft: %v", err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not stop writes on Windows")
	}
	dir := ed.Store.PlanDir(e.ID)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o750) }) //nolint:gosec // restore the test folder
	if _, err := ed.SaveEdit(ctx, e.ID, e.UpdatedAt, moved(3)); err == nil {
		t.Fatal("a working copy that cannot be written must fail")
	}
	if _, _, err := ed.PublishEdit(ctx, e.ID, e.UpdatedAt, moved(3)); err == nil {
		t.Fatal("a model that cannot be written must fail")
	}
	if got, _ := ed.Store.Get(e.ID); got.Status != Draft || got.EditDraft != nil {
		t.Fatalf("a failed write must leave the catalogue as it was: %+v", got)
	}
}
