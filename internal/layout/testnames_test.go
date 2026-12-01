package layout

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// A test says what kind it is in its name, so `go test -run '^TestUnit'` or
// `-run '^TestAcc'` picks one kind:
//   - TestUnit: in-process, with fakes; it needs nothing installed.
//   - TestAcc: against something real (a container, a cloud, the built
//     binary) or a contract suite run against a stand-in. Everything in
//     test/acceptance is TestAcc.
var (
	unitOrAcc = regexp.MustCompile(`^Test(Unit|Acc)[A-Z0-9_]`)
	accOnly   = regexp.MustCompile(`^TestAcc[A-Z0-9_]`)
)

// testNameViolation is why a test function's name breaks the convention, or "".
// dir is the test file's directory, slash-separated from the repository root.
func testNameViolation(dir, name string) string {
	if name == "TestMain" {
		return "" // go test's own hook
	}
	if within(dir, "test/acceptance") {
		if !accOnly.MatchString(name) {
			return "an acceptance test is named TestAcc…"
		}
		return ""
	}
	if !unitOrAcc.MatchString(name) {
		return "a test is named TestUnit… or TestAcc…"
	}
	return ""
}

func TestUnitTestNamesSayTheirKind(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate repository root")
	}
	root := filepath.Join(filepath.Dir(file), "..", "..")
	files := token.NewFileSet()
	seen := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("walk source: %w", walkErr)
		}
		if entry.IsDir() {
			if path != root && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules" || entry.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		parsed, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return fmt.Errorf("relative path: %w", err)
		}
		for _, decl := range parsed.Decls {
			name, isTest := testFunc(decl)
			if !isTest {
				continue
			}
			seen++
			if violation := testNameViolation(filepath.ToSlash(rel), name); violation != "" {
				t.Errorf("%s: %s: %s", filepath.ToSlash(filepath.Join(rel, filepath.Base(path))), name, violation)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 100 {
		t.Fatalf("found only %d tests; is the walk looking in the right place?", seen)
	}
}

func TestUnitTestNameRules(t *testing.T) {
	cases := []struct {
		dir, name string
		allowed   bool
	}{
		{"internal/floorplans/core", "TestUnitParses", true},
		{"internal/platform/blob/s3", "TestAccContractOnMinIO", true},
		{"internal/floorplans/core", "TestParses", false},
		{"internal/floorplans/processing/autotrace", "TestAccuracy", false}, // accuracy, not acceptance
		{"internal/floorplans/processing/autotrace", "TestUnitAccuracy", true},
		{"internal/app", "TestMain", true},
		{"test/acceptance", "TestAccFeatures", true},
		{"test/acceptance", "TestUnitFeatures", false},
		{"test/acceptance/terraform", "TestUnitPlan", false},
	}
	for _, tc := range cases {
		t.Run(tc.dir+"/"+tc.name, func(t *testing.T) {
			violation := testNameViolation(tc.dir, tc.name)
			if (violation == "") != tc.allowed {
				t.Fatalf("allowed=%v, violation=%q", tc.allowed, violation)
			}
		})
	}
}

// testFunc is the name of a function go test runs as a test (or TestMain).
func testFunc(decl ast.Decl) (string, bool) {
	fn, ok := decl.(*ast.FuncDecl)
	if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") || len(fn.Type.Params.List) != 1 {
		return "", false
	}
	star, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return "", false
	}
	sel, ok := star.X.(*ast.SelectorExpr)
	return fn.Name.Name, ok && (sel.Sel.Name == "T" || sel.Sel.Name == "M")
}
