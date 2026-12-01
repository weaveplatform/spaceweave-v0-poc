package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestUnitInvalidError(t *testing.T) {
	err := fmt.Errorf("save: %w", &InvalidError{Kind: ErrInvalid, Problems: []string{"name: too long", "theme 1: needs a title"}})
	var inv *InvalidError
	if !errors.Is(err, ErrInvalid) || !errors.As(err, &inv) || len(inv.Problems) != 2 {
		t.Fatalf("%v", err)
	}
	if want := "save: branding: invalid brand: name: too long; theme 1: needs a title"; err.Error() != want {
		t.Errorf("%q", err.Error())
	}
	if errors.Is(err, ErrStale) {
		t.Error("an invalid brand is not stale")
	}
}

func TestUnitView(t *testing.T) {
	s := Settings{
		Brand:  Brand{Name: "Acme", Logos: map[LogoKind]Logo{LogoFull: {SHA256: "abc", Type: "image/png", Size: 3}}},
		Source: Edited, Editable: true, Version: "v1",
	}
	data, err := json.Marshal(s.View("/api/v1/branding/assets/"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"name":"Acme","logos":{"full":{"url":"/api/v1/branding/assets/abc","type":"image/png","size":3}},` +
		`"source":"edited","editable":true,"version":"v1"}`
	if string(data) != want {
		t.Errorf("%s", data)
	}
	if data, _ := json.Marshal(Settings{Source: Builtin}.View("/x/")); !strings.Contains(string(data), `"logos":{}`) {
		t.Errorf("no logos must still send an object: %s", data)
	}
}
