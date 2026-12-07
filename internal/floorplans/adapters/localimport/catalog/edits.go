package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/weaveplatform/spaceweave/internal/floorplans/api"
	"github.com/weaveplatform/spaceweave/internal/floorplans/core"
	"github.com/weaveplatform/spaceweave/internal/floorplans/processing/plan"
)

// The files a layout edit keeps beside the traced artifacts. A new trace
// removes both (Forget), since it replaces the model they were made to.
const (
	// EditFile is the unpublished working copy.
	EditFile = "edit.json"
	// TracedFile is the model as traced, kept when an edit is published
	// over plan.json.
	TracedFile = "plan.traced.json"
	// ModelFile is the plan's model, as the worker writes it.
	ModelFile = "plan.json"
)

// MaxEditItems bounds an edited layout. A busy floor has a few hundred
// items; this is far above that and well under what the page can draw.
const MaxEditItems = 5000

// editFile is EditFile's content.
type editFile struct {
	BasedOn   time.Time  `json:"basedOn"`
	SavedAt   time.Time  `json:"savedAt"`
	Furniture []api.Item `json:"furniture"`
}

// Editor saves layout edits into a Store, checking each layout with the
// same validator a trace must pass.
type Editor struct {
	Store     *Store
	Validator plan.Validator
}

var _ api.Edits = Editor{}

// SaveEdit keeps furniture as the plan's unpublished working copy.
func (ed Editor) SaveEdit(ctx context.Context, id string, basedOn time.Time, furniture []api.Item) (api.Entry, error) {
	if _, err := ed.merge(ctx, id, furniture); err != nil {
		return api.Entry{}, err
	}
	var now api.Entry
	err := ed.Store.Update(func(c *Catalog) error {
		e, err := c.find(id)
		if err != nil {
			return err
		}
		if err := core.Edit(e, false, basedOn, ed.Store.Now); err != nil {
			return err //nolint:wrapcheck // lifecycle errors identify the plan
		}
		data, err := json.MarshalIndent(editFile{BasedOn: basedOn.UTC(), SavedAt: *e.EditDraft, Furniture: furniture}, "", " ")
		if err != nil {
			return fmt.Errorf("encode edit: %w", err)
		}
		if err := WriteFile(filepath.Join(ed.Store.PlanDir(id), EditFile), append(data, '\n')); err != nil {
			return err
		}
		now = *e
		return nil
	})
	if err == nil {
		ed.Store.publish(ctx, api.EventPlanEdited, api.PlanEvent{Plan: id, Status: now.Status})
	}
	return now, err
}

// PublishEdit makes furniture the plan's model. The traced model is kept
// the first time, so later edits never lose it.
func (ed Editor) PublishEdit(ctx context.Context, id string, basedOn time.Time, furniture []api.Item) (api.Status, api.Entry, error) {
	model, err := ed.merge(ctx, id, furniture)
	if err != nil {
		return "", api.Entry{}, err
	}
	var (
		was api.Status
		now api.Entry
	)
	err = ed.Store.Update(func(c *Catalog) error {
		e, err := c.find(id)
		if err != nil {
			return err
		}
		was = e.Status
		if err := core.Edit(e, true, basedOn, ed.Store.Now); err != nil {
			was = ""
			return err //nolint:wrapcheck // lifecycle errors identify the plan
		}
		dir := ed.Store.PlanDir(id)
		traced := filepath.Join(dir, TracedFile)
		if _, err := os.Stat(traced); errors.Is(err, fs.ErrNotExist) {
			if err := copyFile(filepath.Join(dir, ModelFile), traced); err != nil {
				return err
			}
		}
		if err := WriteFile(filepath.Join(dir, ModelFile), model); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(dir, EditFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove edit: %w", err)
		}
		now = *e
		return nil
	})
	if err == nil {
		ed.Store.publish(ctx, api.EventPlanPublished, planMoved(now, was))
	}
	return was, now, err
}

// DiscardEdit drops the working copy. Discarding when there is none
// succeeds, so a retried request does no harm.
func (ed Editor) DiscardEdit(ctx context.Context, id string) (api.Entry, error) {
	var (
		now api.Entry
		had bool
	)
	err := ed.Store.Update(func(c *Catalog) error {
		e, err := c.find(id)
		if err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(ed.Store.PlanDir(id), EditFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove edit: %w", err)
		}
		had = e.EditDraft != nil
		e.EditDraft = nil
		now = *e
		return nil
	})
	if err == nil && had {
		ed.Store.publish(ctx, api.EventEditDiscarded, api.PlanEvent{Plan: id, Status: now.Status})
	}
	return now, err
}

// merge puts furniture into the plan's current model and checks the
// result, returning the new model. It runs outside the catalogue lock: the
// validator starts a process, and core.Edit rechecks under the lock that
// the plan has not changed meanwhile.
func (ed Editor) merge(ctx context.Context, id string, furniture []api.Item) ([]byte, error) {
	if problems := checkItems(furniture); len(problems) > 0 {
		return nil, &api.EditError{Problems: problems}
	}
	if _, err := ed.Store.Get(id); err != nil {
		return nil, err
	}
	data, err := readFile(filepath.Join(ed.Store.PlanDir(id), ModelFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s has no model to edit", api.ErrTransition, id)
	}
	if err != nil {
		return nil, fmt.Errorf("read model: %w", err)
	}
	var model map[string]any
	if err := json.Unmarshal(data, &model); err != nil {
		return nil, fmt.Errorf("parse model: %w", err)
	}
	model["furniture"] = furniture
	out, err := json.MarshalIndent(model, "", " ")
	if err != nil {
		return nil, fmt.Errorf("encode model: %w", err)
	}
	problems, err := ed.Validator.Validate(ctx, out)
	if err != nil {
		return nil, fmt.Errorf("validate edit: %w", err)
	}
	if len(problems) > 0 {
		return nil, &api.EditError{Problems: problems}
	}
	return append(out, '\n'), nil
}

// checkItems finds what the plan validator would not say clearly: an item
// without an id or with one used twice, an unknown type, or a coordinate
// that is not a finite number. The validator still checks each item's
// shape and that it stays inside the outline.
func checkItems(items []api.Item) []string {
	var problems []string
	if len(items) > MaxEditItems {
		return []string{fmt.Sprintf("%d furniture items; at most %d", len(items), MaxEditItems)}
	}
	seen := map[string]bool{}
	for i, it := range items {
		id, _ := it["id"].(string)
		where := fmt.Sprintf("item %d", i)
		switch {
		case id == "":
			problems = append(problems, where+": needs an id")
		case seen[id]:
			problems = append(problems, fmt.Sprintf("item %d: id %s is used twice", i, id))
		default:
			seen[id] = true
			where = "item " + id
		}
		if t, _ := it["type"].(string); !known(t) {
			problems = append(problems, fmt.Sprintf("%s: type %q is not a furniture type", where, t))
		}
		for _, k := range []string{"x", "y"} {
			if v, ok := it[k].(float64); !ok || math.IsNaN(v) || math.IsInf(v, 0) {
				problems = append(problems, fmt.Sprintf("%s: %s must be a number", where, k))
			}
		}
	}
	return problems
}

func known(t string) bool { _, ok := plan.Types[t]; return ok }

// Forget removes a plan's layout edit files, for a new trace that replaces
// its model. A file already gone is fine.
func (s *Store) Forget(id string) error {
	for _, name := range []string{EditFile, TracedFile} {
		if err := os.Remove(filepath.Join(s.PlanDir(id), name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("forget edits: %w", err)
		}
	}
	return nil
}
