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

func schema(sql string) sqldb.Migrations {
	return sqldb.Migrations{Module: "things", FS: fstest.MapFS{
		"postgres/0001_things.sql": &fstest.MapFile{Data: []byte(sql)},
		"sqlite/0001_things.sql":   &fstest.MapFile{Data: []byte(sql)},
	}}
}

func TestUnitOpenDatabaseMigratesTheDefaultFile(t *testing.T) {
	c := config.Default()
	c.Output = t.TempDir()
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	db, err := OpenDatabase(t.Context(), c, []sqldb.Migrations{schema("CREATE TABLE things (id TEXT);")}, log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if db.String() != "sqlite "+filepath.Join(c.Output, ".spaceweave.db") {
		t.Fatalf("opened %s", db)
	}
	if !strings.Contains(logs.String(), "migrated module=things version=1 name=things") {
		t.Fatalf("log %q", logs.String())
	}
	for _, m := range Schemas {
		if err := sqldb.Check(m); err != nil {
			t.Error(err)
		}
	}
}

func TestUnitOpenDatabaseFailures(t *testing.T) {
	c := config.Default()
	c.Database.URL = "mysql://db"
	if _, err := OpenDatabase(t.Context(), c, nil, slog.Default()); !errors.Is(err, sqldb.ErrURL) {
		t.Fatalf("bad url: %v", err)
	}
	c.Database.URL = "sqlite:" + filepath.Join(t.TempDir(), "x.db")
	_, err := OpenDatabase(t.Context(), c, []sqldb.Migrations{schema("NOT SQL;")}, slog.Default())
	if !errors.Is(err, sqldb.ErrMigration) {
		t.Fatalf("broken migration: %v", err)
	}
}
