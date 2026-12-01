package sqldb_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb/sqldbtest"
)

// things is a module whose two migrations create a table and add a column,
// written once for both engines.
func things() sqldb.Migrations {
	files := fstest.MapFS{}
	for _, d := range []string{"postgres", "sqlite"} {
		files[d+"/0001_things.sql"] = &fstest.MapFile{Data: []byte(
			"CREATE TABLE things (id TEXT PRIMARY KEY, label TEXT NOT NULL);\n" +
				"CREATE INDEX things_label ON things (label);")}
		files[d+"/0002_count.sql"] = &fstest.MapFile{Data: []byte(
			"ALTER TABLE things ADD COLUMN n INTEGER NOT NULL DEFAULT 0;")}
	}
	return sqldb.Migrations{Module: "things", FS: files}
}

func open(t *testing.T, url string) *sqldb.DB {
	t.Helper()
	db, err := sqldb.Open(t.Context(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func count(t *testing.T, db *sqldb.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM things").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// contract is what both engines must do alike.
func contract(t *testing.T, url string, want sqldb.Dialect) {
	ctx := t.Context()
	db := open(t, url)
	if db.Dialect() != want {
		t.Fatalf("dialect %s, want %s", db.Dialect(), want)
	}

	t.Run("status before any migration leaves the database alone", func(t *testing.T) {
		st, err := db.Status(ctx, things())
		if err != nil || len(st) != 2 || st[0].Applied || st[1].Applied {
			t.Fatalf("status %+v (%v), want two unapplied", st, err)
		}
		if st[1].Version != 2 || st[1].Name != "count" || st[1].Module != "things" {
			t.Fatalf("status %+v", st[1])
		}
	})

	t.Run("migrate applies each file once", func(t *testing.T) {
		applied, err := db.Migrate(ctx, things())
		if err != nil || len(applied) != 2 {
			t.Fatalf("applied %d (%v), want 2", len(applied), err)
		}
		again, err := db.Migrate(ctx, things())
		if err != nil || len(again) != 0 {
			t.Fatalf("second run applied %d (%v), want none", len(again), err)
		}
		st, err := db.Status(ctx, things())
		if err != nil || !st[0].Applied || !st[1].Applied || st[1].AppliedAt == "" {
			t.Fatalf("status %+v (%v), want both applied", st, err)
		}
	})

	t.Run("a unique key broken is a conflict", func(t *testing.T) {
		if _, err := db.Exec(ctx, "INSERT INTO things (id, label) VALUES (?, ?)", "a", "first"); err != nil {
			t.Fatal(err)
		}
		_, err := db.Exec(ctx, "INSERT INTO things (id, label) VALUES (?, ?)", "a", "again")
		if !errors.Is(err, sqldb.ErrConflict) {
			t.Fatalf("duplicate insert: %v, want ErrConflict", err)
		}
		if _, err := db.Exec(ctx, "INSERT INTO nowhere VALUES (1)"); err == nil || errors.Is(err, sqldb.ErrConflict) {
			t.Fatalf("missing table: %v, want a plain error", err)
		}
	})

	t.Run("a transaction commits or rolls back as a whole", func(t *testing.T) {
		before := count(t, db)
		err := db.Tx(ctx, func(ctx context.Context) error {
			if !db.InTx(ctx) {
				t.Error("InTx false inside Tx")
			}
			_, err := db.Exec(ctx, "INSERT INTO things (id, label) VALUES (?, ?)", "b", "kept")
			return err
		})
		if err != nil || count(t, db) != before+1 {
			t.Fatalf("commit: %v, count %d", err, count(t, db))
		}
		boom := errors.New("boom")
		err = db.Tx(ctx, func(ctx context.Context) error {
			if _, err := db.Exec(ctx, "INSERT INTO things (id, label) VALUES (?, ?)", "c", "dropped"); err != nil {
				return err
			}
			return boom
		})
		if !errors.Is(err, boom) || count(t, db) != before+1 {
			t.Fatalf("rollback: %v, count %d", err, count(t, db))
		}
	})

	t.Run("a nested failure rolls back even when its error is dropped", func(t *testing.T) {
		before := count(t, db)
		err := db.Tx(ctx, func(ctx context.Context) error {
			if _, err := db.Exec(ctx, "INSERT INTO things (id, label) VALUES (?, ?)", "d", "outer"); err != nil {
				return err
			}
			_ = db.Tx(ctx, func(context.Context) error { return errors.New("inner") })
			return nil
		})
		if err == nil || !strings.Contains(err.Error(), "inner") || count(t, db) != before {
			t.Fatalf("nested: %v, count %d, want rolled back", err, count(t, db))
		}
	})

	t.Run("a migration changed after it ran is refused", func(t *testing.T) {
		m := things()
		m.FS.(fstest.MapFS)[string(want)+"/0001_things.sql"] = &fstest.MapFile{Data: []byte("SELECT 1;")}
		if _, err := db.Migrate(ctx, m); !errors.Is(err, sqldb.ErrMigration) || !strings.Contains(err.Error(), "changed") {
			t.Fatalf("migrate: %v", err)
		}
		if _, err := db.Status(ctx, m); !errors.Is(err, sqldb.ErrMigration) {
			t.Fatalf("status: %v", err)
		}
	})

	t.Run("a database newer than the build is refused", func(t *testing.T) {
		m := things()
		delete(m.FS.(fstest.MapFS), string(want)+"/0002_count.sql")
		if _, err := db.Migrate(ctx, m); !errors.Is(err, sqldb.ErrMigration) || !strings.Contains(err.Error(), "newer") {
			t.Fatalf("migrate: %v", err)
		}
	})

	t.Run("a migration that fails leaves nothing behind", func(t *testing.T) {
		m := sqldb.Migrations{Module: "broken", FS: fstest.MapFS{
			string(want) + "/0001_half.sql": &fstest.MapFile{Data: []byte(
				"CREATE TABLE half (id INTEGER);\nCREATE TABLE half (id INTEGER);")},
		}}
		if _, err := db.Migrate(ctx, m); !errors.Is(err, sqldb.ErrMigration) {
			t.Fatalf("migrate: %v", err)
		}
		st, err := db.Status(ctx, m)
		if err != nil || st[0].Applied {
			t.Fatalf("status %+v (%v), want unapplied", st, err)
		}
		if _, err := db.Exec(ctx, "SELECT * FROM half"); err == nil {
			t.Fatal("half table survived the failed migration")
		}
	})
}

// racing: migrators started together apply each file exactly once.
func racing(t *testing.T, url string) {
	var wg sync.WaitGroup
	totals := make([]int, 4)
	errs := make([]error, 4)
	for i := range totals {
		wg.Go(func() {
			db, err := sqldb.Open(t.Context(), url)
			if err != nil {
				errs[i] = err
				return
			}
			defer func() { _ = db.Close() }()
			applied, err := db.Migrate(t.Context(), things())
			totals[i], errs[i] = len(applied), err
		})
	}
	wg.Wait()
	sum := 0
	for i := range totals {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		sum += totals[i]
	}
	if sum != 2 {
		t.Fatalf("applied %d in all, want 2", sum)
	}
}

func TestUnitSQLiteContract(t *testing.T) {
	contract(t, sqldbtest.SQLite(t), sqldb.SQLite)
}

func TestUnitSQLiteInMemory(t *testing.T) {
	db := open(t, "sqlite:"+sqldb.Memory)
	if _, err := db.Migrate(t.Context(), things()); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db); n != 0 {
		t.Fatalf("count %d", n)
	}
}

func TestUnitSQLiteMigratorsRace(t *testing.T) {
	racing(t, sqldbtest.SQLite(t))
}

func TestAccPostgresContract(t *testing.T) {
	contract(t, sqldbtest.Postgres(t), sqldb.Postgres)
}

func TestAccPostgresMigratorsRace(t *testing.T) {
	racing(t, sqldbtest.Postgres(t))
}

// TestUnitSQLiteFileIsPrivate: the database holds password hashes and token
// digests, so its file is the owner's alone, and its folder is made for it.
func TestUnitSQLiteFileIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix permission bits")
	}
	path := filepath.Join(t.TempDir(), "new", "folder", "spaceweave.db")
	db := open(t, "sqlite:"+path)
	if db.String() != "sqlite "+path {
		t.Fatalf("String %q", db.String())
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v (%v), want 0600", fi.Mode().Perm(), err)
	}
}

// TestUnitSQLiteOddPaths: a path is a path, not URI syntax, so "%", "?" and
// "#" in it name the file they spell. Windows forbids "?" in a file name.
func TestUnitSQLiteOddPaths(t *testing.T) {
	dir := t.TempDir()
	name := "a%20b?c#d.db"
	if runtime.GOOS == "windows" {
		name = "a%20b#c d.db"
	}
	path := filepath.Join(dir, name)
	db := open(t, "sqlite:"+path)
	if _, err := db.Migrate(t.Context(), things()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file not at the path it was given: %v", err)
	}
}

func TestUnitOpenRefusals(t *testing.T) {
	// A database under a path that is a file can't be made.
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ url, want string }{
		{"mysql://root@db/x", "want postgres://"},
		{"sqlite:", "needs a path"},
		{"sqlite:" + filepath.Join(file, "under.db"), "database folder"},
		{"postgres://u:hunter2@[::1", "not a PostgreSQL URL"},
		{"postgres://u:hunter2@127.0.0.1:1/x?connect_timeout=1", "postgres 127.0.0.1:1/x"},
		{"postgres://u:hunter2@host/x?sslmode=bogus", "not a PostgreSQL URL"},
	} {
		_, err := sqldb.Open(t.Context(), tc.url)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Open(%q) = %v, want %q", tc.url, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "hunter2") {
			t.Errorf("Open(%q) leaked the password: %v", tc.url, err)
		}
	}
}

func TestUnitRebind(t *testing.T) {
	if got := sqldb.SQLite.Rebind("SELECT ? WHERE '?' = ?"); got != "SELECT ? WHERE '?' = ?" {
		t.Fatalf("sqlite rebind %q", got)
	}
	if got := sqldb.Postgres.Rebind("SELECT ? WHERE '?' = ? AND x = ?"); got != "SELECT $1 WHERE '?' = $2 AND x = $3" {
		t.Fatalf("postgres rebind %q", got)
	}
}

func TestUnitLoadRefusesMalformedMigrations(t *testing.T) {
	file := func(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }
	for name, m := range map[string]sqldb.Migrations{
		"bad module":  {Module: "Bad-Name", FS: fstest.MapFS{}},
		"no folder":   {Module: "x", FS: fstest.MapFS{}},
		"bad name":    {Module: "x", FS: fstest.MapFS{"sqlite/1_first.sql": file("")}},
		"gap":         {Module: "x", FS: fstest.MapFS{"sqlite/0001_a.sql": file(""), "sqlite/0003_c.sql": file("")}},
		"starts at 2": {Module: "x", FS: fstest.MapFS{"sqlite/0002_b.sql": file("")}},
		"folder":      {Module: "x", FS: fstest.MapFS{"sqlite/0001_a.sql/x": file("")}},
	} {
		if _, err := sqldb.Load(m, sqldb.SQLite); !errors.Is(err, sqldb.ErrMigration) {
			t.Errorf("%s: %v, want ErrMigration", name, err)
		}
	}
}

func TestUnitCheckComparesEngines(t *testing.T) {
	if err := sqldb.Check(things()); err != nil {
		t.Fatal(err)
	}
	file := &fstest.MapFile{Data: []byte("SELECT 1;")}
	for name, fs := range map[string]fstest.MapFS{
		"postgres only": {"postgres/0001_a.sql": file},
		"sqlite only":   {"postgres/0001_a.sql": file, "sqlite/0001_b.sql": file},
		"no sqlite":     {"postgres/0001_a.sql": file, "sqlite": &fstest.MapFile{}},
	} {
		if err := sqldb.Check(sqldb.Migrations{Module: "x", FS: fs}); !errors.Is(err, sqldb.ErrMigration) {
			t.Errorf("%s: %v, want ErrMigration", name, err)
		}
	}
	if err := sqldb.Check(sqldb.Migrations{Module: "x", FS: fstest.MapFS{}}); !errors.Is(err, sqldb.ErrMigration) {
		t.Errorf("empty: %v", err)
	}
}

// TestUnitClosedDatabase: every call on a closed pool reports it rather than
// half-working.
func TestUnitClosedDatabase(t *testing.T) {
	db, err := sqldb.Open(t.Context(), sqldbtest.SQLite(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if err := db.Tx(ctx, func(context.Context) error { return nil }); err == nil {
		t.Error("Tx on a closed pool")
	}
	if _, err := db.Migrate(ctx, things()); err == nil {
		t.Error("Migrate on a closed pool")
	}
	if _, err := db.Status(ctx, things()); err == nil {
		t.Error("Status on a closed pool")
	}
	if _, err := db.Query(ctx, "SELECT 1"); err == nil {
		t.Error("Query on a closed pool")
	}
}

func TestUnitUnparsableURLsStayRedacted(t *testing.T) {
	_, err := sqldb.Open(t.Context(), "pg://u:hunter2@%zz/x")
	if err == nil || strings.Contains(err.Error(), "hunter2") || !strings.Contains(err.Error(), "credentials") {
		t.Fatalf("Open = %v", err)
	}
}
