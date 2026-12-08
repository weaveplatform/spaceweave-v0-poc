package optable

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/api"
)

func contract(servers, extensions string) Contract {
	return Contract{API: "test", Document: []byte(`openapi: 3.0.3
info: {title: t, version: "1"}
` + servers + `
paths:
  /things/{id}:
    get:
      operationId: getThing
      parameters: [{in: path, name: id, required: true, schema: {type: string}}]
` + extensions + `
      responses: {"200": {description: ok}}
    put:
      operationId: putThing
      parameters: [{in: path, name: id, required: true, schema: {type: string}}]
      x-spaceweave-idempotent: true
      responses: {"204": {description: ok}}
  /things:
    post:
      operationId: makeThing
      x-spaceweave-cost: standard
      responses: {"201": {description: ok}}
`)}
}

const oneServer = "servers: [{url: /test/v1/}]"

func TestUnitRead(t *testing.T) {
	ops, err := Read(contract(oneServer, "      x-spaceweave-cost: expensive"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Operation{
		{ID: "makeThing", API: "test", Method: "POST", Path: "/test/v1/things", Cost: Standard},
		{ID: "getThing", API: "test", Method: "GET", Path: "/test/v1/things/{id}", Cost: Expensive},
		{ID: "putThing", API: "test", Method: "PUT", Path: "/test/v1/things/{id}", Cost: Standard, Idempotent: true},
	}
	if len(ops) != len(want) {
		t.Fatalf("got %+v", ops)
	}
	for i := range want {
		if ops[i] != want[i] {
			t.Fatalf("row %d: got %+v, want %+v", i, ops[i], want[i])
		}
	}
}

func TestUnitReadRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		c    Contract
		want error
	}{
		"not yaml":      {Contract{API: "x", Document: []byte("{")}, ErrContract},
		"invalid":       {Contract{API: "x", Document: []byte("openapi: 3.0.3\npaths: {}\n")}, ErrContract},
		"two servers":   {contract("servers: [{url: /a}, {url: /b}]", ""), ErrContract},
		"unknown cost":  {contract(oneServer, "      x-spaceweave-cost: cheap"), ErrCost},
		"cost not text": {contract(oneServer, "      x-spaceweave-cost: 3"), ErrCost},
		"flag not bool": {contract(oneServer, "      x-spaceweave-idempotent: yes please"), ErrFlag},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Read(tc.c); !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestUnitSource(t *testing.T) {
	ops := []Operation{{ID: "getThing", API: "test", Method: "GET", Path: "/t/{id}", Cost: Expensive}}
	src, err := Source(SDK, ops)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(src, []byte(`{ID: "getThing", API: "test", Method: "GET", Path: "/t/{id}", Cost: CostExpensive, Idempotent: false},`)) ||
		!bytes.HasPrefix(src, []byte("// Code generated")) {
		t.Fatalf("source:\n%s", src)
	}
	if _, err := Source(Target{Package: "bad package"}, ops); err == nil {
		t.Fatal("unformattable source accepted")
	}
}

func TestUnitGenerate(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"api", filepath.Dir(Server.Output), filepath.Dir(SDK.Output)} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := Generate(root); err == nil {
		t.Fatal("generated without contracts")
	}
	for name, doc := range map[string][]byte{"api": api.Product, "operator": api.Operator} {
		if err := os.WriteFile(filepath.Join(root, "api", name+".openapi.yaml"), doc, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Generate(root); err != nil {
		t.Fatal(err)
	}
	for _, target := range Targets {
		b, err := os.ReadFile(filepath.Join(root, target.Output))
		if err != nil {
			t.Fatal(err)
		}
		// The committed tables are what make generate wrote; this test
		// keeps them honest without running the Makefile.
		committed, err := os.ReadFile(filepath.Join("..", "..", "..", target.Output))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(b, committed) {
			t.Fatalf("%s is stale; run make generate", target.Output)
		}
		if !strings.Contains(string(b), `"uploadFloorplan"`) {
			t.Fatalf("%s lacks uploads", target.Output)
		}
	}
	bad := filepath.Join(root, "api", "operator.openapi.yaml")
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Generate(root); !errors.Is(err, ErrContract) {
		t.Fatalf("got %v", err)
	}
	if err := os.WriteFile(bad, api.Operator, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(root, filepath.Dir(SDK.Output))); err != nil {
		t.Fatal(err)
	}
	if err := Generate(root); err == nil {
		t.Fatal("wrote into a missing folder")
	}
}

func TestUnitSourceFailsGenerate(t *testing.T) {
	saved := Targets
	t.Cleanup(func() { Targets = saved })
	Targets = []Target{{Package: "bad package"}}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "api"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string][]byte{"api": api.Product, "operator": api.Operator} {
		if err := os.WriteFile(filepath.Join(root, "api", name+".openapi.yaml"), doc, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Generate(root); err == nil {
		t.Fatal("generated an unformattable table")
	}
}
