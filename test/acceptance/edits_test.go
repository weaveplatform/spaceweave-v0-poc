package acceptance

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

var errEdit = errors.New("layout edit")

// artifact downloads one of the floorplan's model artifacts.
func (w *featureWorld) artifact(kind string) (map[string]any, error) {
	path := filepath.Join(w.t.TempDir(), kind+".json")
	if _, err := w.cli("floorplans", "artifact", w.id, kind, "--output", path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path) //nolint:gosec // the test's own folder
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", kind, err)
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("decode %s: %w", kind, err)
	}
	return m, nil
}

// editLayout sends the traced furniture with a tree added, through the
// remote CLI. The tree stands at the middle of the first room, which is on
// the floor, or else far outside it. A non-empty basedOn replaces the one
// the CLI would read from the floorplan. A refusal is recorded for the
// next step rather than failing this one.
func (w *featureWorld) editLayout(action string, inside bool, basedOn string) error {
	model, err := w.artifact("model")
	if err != nil {
		return err
	}
	rooms, _ := model["rooms"].([]any)
	if len(rooms) == 0 {
		return fmt.Errorf("%w: the traced model has no rooms", errEdit)
	}
	poly, _ := rooms[0].(map[string]any)["polygon"].([]any)
	var x, y float64
	for _, p := range poly {
		pt, _ := p.([]any)
		x += pt[0].(float64) / float64(len(poly))
		y += pt[1].(float64) / float64(len(poly))
	}
	if !inside {
		x = -1000
	}
	furniture, _ := model["furniture"].([]any)
	furniture = append(furniture, map[string]any{"id": "e-tree", "type": "tree", "x": x, "y": y, "r": 0.3})
	data, err := json.Marshal(furniture)
	if err != nil {
		return fmt.Errorf("encode layout: %w", err)
	}
	file := filepath.Join(w.t.TempDir(), "layout.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		return fmt.Errorf("write layout: %w", err)
	}
	args := []string{"floorplans", "edit", action, w.id, file}
	if basedOn != "" {
		args = append(args, "--based-on", basedOn)
	}
	_, w.cliError, w.cliCode = control(w.t, w.server.base, featureProductToken, featureOperatorToken, args...)
	return nil
}

func (w *featureWorld) savedEdit() error {
	if w.cliCode != 0 {
		return fmt.Errorf("%w: save exit %d: %s", errEdit, w.cliCode, w.cliError)
	}
	out, err := w.cli("floorplans", "get", w.id)
	if err != nil {
		return err
	}
	var plan struct{ Status, EditDraft string }
	if err := json.Unmarshal(out, &plan); err != nil {
		return fmt.Errorf("decode floorplan: %w", err)
	}
	if plan.Status != "draft" || plan.EditDraft == "" {
		return fmt.Errorf("%w: after saving: %s", errEdit, out)
	}
	return nil
}

// publishSaved publishes the edit artifact as downloaded, so its basedOn
// is the one the save recorded.
func (w *featureWorld) publishSaved() error {
	path := filepath.Join(w.t.TempDir(), "edit.json")
	if _, err := w.cli("floorplans", "artifact", w.id, "edit", "--output", path); err != nil {
		return err
	}
	_, err := w.cli("floorplans", "edit", "publish", w.id, path)
	return err
}

func (w *featureWorld) publishedTree() error {
	hasTree := func(m map[string]any) bool {
		items, _ := m["furniture"].([]any)
		for _, it := range items {
			if it.(map[string]any)["id"] == "e-tree" {
				return true
			}
		}
		return false
	}
	model, err := w.artifact("model")
	if err != nil {
		return err
	}
	traced, err := w.artifact("traced")
	if err != nil {
		return err
	}
	if !hasTree(model) || hasTree(traced) {
		return fmt.Errorf("%w: model has the tree %v, traced has it %v", errEdit, hasTree(model), hasTree(traced))
	}
	return nil
}
