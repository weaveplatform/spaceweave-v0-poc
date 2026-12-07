package sdk

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	contracts "github.com/weaveplatform/spaceweave/api"
)

// unwrapped holds the operations pkg/sdk deliberately leaves to the
// generated clients, keyed by "<client>.<operationId>".
var unwrapped = map[string]string{
	"API.signIn":  "browser cookie session; SDK clients authenticate with tokens",
	"API.signOut": "browser cookie session; SDK clients authenticate with tokens",
}

// sdkCalls is every generated method pkg/sdk's non-test code calls, as
// "<client>.<Method>" with the client field it is called through.
func sdkCalls(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			method, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if field, ok := method.X.(*ast.SelectorExpr); ok && (field.Sel.Name == "API" || field.Sel.Name == "Operator") {
				calls[field.Sel.Name+"."+method.Sel.Name] = true
			}
			return true
		})
	}
	return calls
}

func TestUnitSDKWrapsEveryOperation(t *testing.T) {
	calls := sdkCalls(t)
	var missing []string
	for _, spec := range []struct {
		client   string
		document []byte
	}{{"API", contracts.Product}, {"Operator", contracts.Operator}} {
		doc, err := openapi3.NewLoader().LoadFromData(spec.document)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range doc.Paths.Map() {
			for _, operation := range item.Operations() {
				id := operation.OperationID
				key := spec.client + "." + id
				if _, skipped := unwrapped[key]; skipped {
					if wrapped(calls, spec.client, id) {
						t.Errorf("%s is wrapped; remove it from the skip list", key)
					}
					continue
				}
				if !wrapped(calls, spec.client, id) {
					missing = append(missing, key)
				}
			}
		}
	}
	slices.Sort(missing)
	for _, key := range missing {
		t.Errorf("%s has no pkg/sdk wrapper: add one in pkg/sdk, or an entry with its reason in unwrapped", key)
	}
}

// wrapped accepts each method oapi-codegen generates for an operation.
func wrapped(calls map[string]bool, client, operationID string) bool {
	method := strings.ToUpper(operationID[:1]) + operationID[1:]
	return slices.ContainsFunc([]string{"", "WithBody", "WithResponse", "WithBodyWithResponse"}, func(suffix string) bool {
		return calls[client+"."+method+suffix]
	})
}
