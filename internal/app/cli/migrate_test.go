package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

func TestUnitMigrateUpAndStatus(t *testing.T) {
	e := newEnv(t, nil)
	sql := &fstest.MapFile{Data: []byte("CREATE TABLE things (id TEXT);")}
	app := e.app()
	app.Schemas = []sqldb.Migrations{{Module: "things", FS: fstest.MapFS{
		"postgres/0001_things.sql": sql, "sqlite/0001_things.sql": sql,
	}}}
	run := func(args ...string) (int, string) {
		e.stdout.Reset()
		return Execute(context.Background(), app, args), e.stdout.String()
	}

	code, out := run("migrate", "status")
	if code != 0 || !strings.Contains(out, "things  0001     things  pending") {
		t.Fatalf("status before: %d %q %s", code, out, e.stderr)
	}
	code, out = run("migrate", "up")
	want := "up to date: things in sqlite " + filepath.Join(e.dir, "generated", ".spaceweave.db")
	if code != 0 || !strings.Contains(out, want) || !strings.Contains(e.stderr.String(), "migrated module=things") {
		t.Fatalf("up: %d %q %s", code, out, e.stderr)
	}
	code, out = run("migrate", "status")
	if code != 0 || strings.Contains(out, "pending") || !strings.Contains(out, "things  0001") {
		t.Fatalf("status after: %d %q", code, out)
	}

	// A migration edited after it ran stops both.
	app.Schemas[0].FS.(fstest.MapFS)["sqlite/0001_things.sql"] = &fstest.MapFile{Data: []byte("SELECT 1;")}
	for _, sub := range []string{"up", "status"} {
		if code, _ := run("migrate", sub); code != 1 || !strings.Contains(e.stderr.String(), "changed after it was applied") {
			t.Fatalf("%s on an edited migration: %d %s", sub, code, e.stderr)
		}
	}
}

func TestUnitMigrateRefusesABadDatabase(t *testing.T) {
	e := newEnv(t, nil)
	e.vars["SPACEWEAVE_DATABASE_URL"] = "mysql://db/x"
	if code := e.run("migrate", "status"); code != 1 || !strings.Contains(e.stderr.String(), "database.url") {
		t.Fatalf("status: %d %s", code, e.stderr)
	}
	e.vars["SPACEWEAVE_DATABASE_URL"] = "sqlite:" + filepath.Join(e.dir, "generated")
	if err := mkdir(filepath.Join(e.dir, "generated")); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"up", "status"} {
		if code := e.run("migrate", sub); code != 1 || !strings.Contains(e.stderr.String(), "database") {
			t.Fatalf("%s on a folder: %d %s", sub, code, e.stderr)
		}
	}
	if code := e.run("migrate", "up", "extra"); code != 2 {
		t.Fatalf("extra argument: %d", code)
	}
}

func mkdir(p string) error { return os.MkdirAll(p, 0o750) }
