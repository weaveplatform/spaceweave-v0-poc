package ctl

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type unreachable struct{}

var errUnreachable = errors.New("server unreachable")

func (unreachable) RoundTrip(*http.Request) (*http.Response, error) { return nil, errUnreachable }

// Every remote command reports a server it can't reach, naming what it was
// doing, and exits 1.
func TestUnitEveryCommandReportsAnUnreachableServer(t *testing.T) {
	dir := t.TempDir()
	layout := filepath.Join(dir, "layout.json")
	brand := filepath.Join(dir, "brand.json")
	logo := filepath.Join(dir, "logo.png")
	profile := filepath.Join(dir, "profile.json")
	for path, body := range map[string]string{
		layout:  `{"basedOn":"2026-01-01T00:00:00Z","furniture":[]}`,
		brand:   `{"name":"Acme"}`,
		logo:    "png",
		profile: `{}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"info"},
		{"whoami"},
		{"floorplans", "list"},
		{"floorplans", "list", "--all"},
		{"floorplans", "get", "p"},
		{"floorplans", "processing", "p"},
		{"floorplans", "delete", "p"},
		{"floorplans", "approve", "p"},
		{"floorplans", "reject", "p"},
		{"floorplans", "retry", "p"},
		{"floorplans", "retrace", "p"},
		{"floorplans", "upload", layout},
		{"floorplans", "files", "attach", "p", layout},
		{"floorplans", "files", "detach", "p", "sha"},
		{"floorplans", "download", "p", "sha"},
		{"floorplans", "artifact", "p", "model"},
		{"floorplans", "edit", "save", "p", layout},
		{"floorplans", "edit", "publish", "p", layout},
		{"floorplans", "edit", "save", "p", layout, "--based-on", ""},
		{"floorplans", "edit", "discard", "p"},
		{"layer-profiles", "get", "acme"},
		{"layer-profiles", "put", "acme", profile},
		{"operator", "runtime"},
		{"operator", "resources", "--count", "1"},
		{"branding", "get"},
		{"branding", "set", brand},
		{"branding", "set", brand, "--based-on", "v1"},
		{"branding", "logo", "icon", logo, "--based-on", "v1"},
		{"branding", "remove-logo", "icon", "--based-on", "v1"},
		{"branding", "reset"},
		{"places", "get"},
		{"places", "list"},
		{"organisation", "set"},
		{"sites", "create", "--name", "S"},
		{"sites", "update", "s"},
		{"sites", "delete", "s"},
		{"buildings", "create", "s", "--name", "B"},
		{"buildings", "update", "b", "--name", "B"},
		{"buildings", "delete", "b"},
		{"floors", "create", "b", "--name", "F"},
		{"floors", "update", "f"},
		{"floors", "delete", "f"},
		{"floors", "assign", "f", "p"},
		{"floors", "unassign", "f", "p"},
		{"tokens", "list"},
		{"tokens", "create", "--name", "T"},
		{"tokens", "revoke", "t"},
		{"users", "list"},
		{"users", "invite", "--email", "a@example.test", "--name", "A"},
		{"users", "disable", "u"},
		{"users", "enable", "u"},
		{"users", "reset-password", "u"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := Execute(t.Context(), App{
				Stdout: &stdout, Stderr: &stderr, HTTPClient: &http.Client{Transport: unreachable{}},
				Getenv: func(k string) (string, bool) {
					return map[string]string{"SPACEWEAVECTL_TOKEN": "swp_test", "HOME": dir}[k], true
				},
			}, args)
			if code != 1 || !strings.Contains(stderr.String(), errUnreachable.Error()) {
				t.Fatalf("exit %d: %s", code, stderr.String())
			}
		})
	}
}
