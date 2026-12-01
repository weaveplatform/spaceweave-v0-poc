package ctl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/pkg/sdk"
)

func TestUnitBranding(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	sent := func(method, path string) request {
		t.Helper()
		r := <-f.requests
		if r.method != method || r.path != path {
			t.Fatalf("want %s %s, got %+v", method, path, r)
		}
		return r
	}
	op := sdk.OperatorPrefix + "/branding"

	if code, stdout, stderr := f.run(t, "", "branding", "get"); code != 0 || !strings.Contains(stdout, `"name": "Acme"`) {
		t.Fatalf("get: %d %s %s", code, stdout, stderr)
	}
	if r := sent("GET", sdk.APIPrefix+"/branding"); r.token != "Bearer product-token" {
		t.Errorf("get used %q", r.token)
	}

	// A `get` reply sent back: its version is the basedOn, reply-only keys go.
	reply := `{"name":"Acme 2","logos":{"full":{"url":"x","type":"image/png","size":1}},"source":"edited","editable":true,"version":"v-file"}`
	if code, _, stderr := f.run(t, "", "branding", "set", write("brand.json", reply)); code != 0 {
		t.Fatal(stderr)
	}
	if r := sent("PUT", op); r.body != `{"basedOn":"v-file","brand":{"name":"Acme 2"}}` || r.token != "Bearer operator-token" {
		t.Fatalf("set: %+v", r)
	}
	// A plain brand from stdin: the current version, fetched first.
	if code, _, stderr := f.run(t, `{"tagline":"Plans"}`, "branding", "set", "-"); code != 0 {
		t.Fatal(stderr)
	}
	sent("GET", op)
	if r := sent("PUT", op); !strings.Contains(r.body, `"basedOn":"v-current"`) {
		t.Fatalf("set stdin: %s", r.body)
	}
	if code, _, stderr := f.run(t, "<svg/>", "branding", "logo", "icon", "-", "--based-on", "v9"); code != 0 {
		t.Fatal(stderr)
	}
	if r := sent("PUT", op+"/logos/icon"); r.query != "basedOn=v9" || r.body != "<svg/>" {
		t.Fatalf("logo: %+v", r)
	}
	if code, _, stderr := f.run(t, "", "branding", "remove-logo", "full"); code != 0 {
		t.Fatal(stderr)
	}
	sent("GET", op)
	if r := sent("DELETE", op+"/logos/full"); r.query != "basedOn=v-current" {
		t.Fatalf("remove: %+v", r)
	}
	if code, _, stderr := f.run(t, "", "branding", "reset"); code != 0 {
		t.Fatal(stderr)
	}
	sent("DELETE", op)

	for name, args := range map[string][]string{
		"not an object": {"set", write("list.json", "[]")},
		"not json":      {"set", write("bad.json", "{")},
		"unknown key":   {"set", write("typo.json", `{"nmae":"x"}`)},
		"bad version":   {"set", write("ver.json", `{"version":3}`)},
		"missing file":  {"set", filepath.Join(dir, "absent.json")},
		"bad slot":      {"logo", "banner", write("logo.svg", "<svg/>")},
		"bad slot rm":   {"remove-logo", "banner"},
		"logo no file":  {"logo", "full", filepath.Join(dir, "absent.svg")},
	} {
		if code, _, _ := f.run(t, "", append([]string{"branding"}, args...)...); code == 0 {
			t.Errorf("%s: succeeded", name)
		}
	}
	select {
	case r := <-f.requests:
		t.Fatalf("a refused change was sent: %+v", r)
	default:
	}
}
