package app

import (
	"bytes"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/weaveplatform/spaceweave/internal/app/config"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

func schema(module, sql string) sqldb.Migrations {
	return sqldb.Migrations{Module: module, FS: fstest.MapFS{
		"postgres/0001_init.sql": &fstest.MapFile{Data: []byte(sql)},
		"sqlite/0001_init.sql":   &fstest.MapFile{Data: []byte(sql)},
	}}
}

func TestUnitOpenDatabasesMigratesTheDefaultFile(t *testing.T) {
	c := config.Default()
	c.Output = t.TempDir()
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	schemas := []sqldb.Migrations{schema("things", "CREATE TABLE things (id TEXT);"), schema("identity", "CREATE TABLE people (id TEXT);")}
	d, err := OpenDatabases(t.Context(), c, schemas, log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if d.For("things") != d.For("identity") || d.For("things").String() != "sqlite "+filepath.Join(c.Output, ".spaceweave.db") {
		t.Fatalf("one shared database by default: %s %s", d.For("things"), d.For("identity"))
	}
	if d.For("nothing") != nil || len(d.Schemas()) != 2 {
		t.Fatal("For or Schemas")
	}
	if !strings.Contains(logs.String(), "migrated module=things version=1 name=init") {
		t.Fatalf("log %q", logs.String())
	}
	for _, m := range Schemas {
		if err := sqldb.Check(m); err != nil {
			t.Error(err)
		}
	}
}

// TestUnitIdentityCanHaveItsOwnDatabase: with database.identityUrl set,
// identity's tables are there and nowhere else.
func TestUnitIdentityCanHaveItsOwnDatabase(t *testing.T) {
	c := config.Default()
	c.Output = t.TempDir()
	c.Database.IdentityURL = "sqlite:" + filepath.Join(t.TempDir(), "identity.db")
	schemas := []sqldb.Migrations{schema("things", "CREATE TABLE things (id TEXT);"), schema("identity", "CREATE TABLE people (id TEXT);")}
	d, err := OpenDatabases(t.Context(), c, schemas, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if d.For("things") == d.For("identity") {
		t.Fatal("identity shares the database")
	}
	if _, err := d.For("things").Exec(t.Context(), "SELECT * FROM people"); err == nil {
		t.Fatal("identity's table is in the shared database")
	}
	if _, err := d.For("identity").Exec(t.Context(), "SELECT * FROM people"); err != nil {
		t.Fatal(err)
	}
}

func TestUnitOpenDatabasesFailures(t *testing.T) {
	c := config.Default()
	c.Database.URL = "mysql://db"
	if _, err := OpenDatabases(t.Context(), c, []sqldb.Migrations{schema("x", "")}, slog.Default()); !errors.Is(err, sqldb.ErrURL) {
		t.Fatalf("bad url: %v", err)
	}
	c.Database.URL = "sqlite:" + filepath.Join(t.TempDir(), "x.db")
	c.Database.IdentityURL = "mysql://db"
	if _, err := OpenDatabases(t.Context(), c, []sqldb.Migrations{schema("x", ""), schema("identity", "")}, slog.Default()); !errors.Is(err, sqldb.ErrURL) {
		t.Fatalf("bad identity url: %v", err)
	}
	c.Database.IdentityURL = ""
	_, err := OpenDatabases(t.Context(), c, []sqldb.Migrations{schema("x", "NOT SQL;")}, slog.Default())
	if !errors.Is(err, sqldb.ErrMigration) {
		t.Fatalf("broken migration: %v", err)
	}
}
