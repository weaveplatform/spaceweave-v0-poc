package sqldb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// ErrMigration is a module's migrations that are malformed, edited after
// they were applied, or older than the database.
var ErrMigration = errors.New("migration")

// Migrations are one module's schema changes. FS holds a postgres/ and a
// sqlite/ folder of NNNN_name.sql files, numbered from 0001 without gaps; the
// two folders list the same versions under the same names (Check), so either
// engine reaches the same schema.
//
// Migrations only go forward: a release that must undo one ships another.
type Migrations struct {
	Module string
	FS     fs.FS
}

// Migration is one numbered file.
type Migration struct {
	Version  int
	Name     string
	SQL      string
	Checksum string
}

// Status is whether one migration has been applied.
type Status struct {
	Module    string
	Version   int
	Name      string
	Applied   bool
	AppliedAt string
}

var fileName = regexp.MustCompile(`^(\d{4})_([a-z0-9_]+)\.sql$`)

// Load reads m's migrations for dialect d, in order.
func Load(m Migrations, d Dialect) ([]Migration, error) {
	if !validModule(m.Module) {
		return nil, fmt.Errorf("%w: module name %q", ErrMigration, m.Module)
	}
	entries, err := fs.ReadDir(m.FS, string(d))
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrMigration, m.Module, err)
	}
	var out []Migration
	for _, e := range entries {
		match := fileName.FindStringSubmatch(e.Name())
		if e.IsDir() || match == nil {
			return nil, fmt.Errorf("%w: %s: %s/%s is not NNNN_name.sql", ErrMigration, m.Module, d, e.Name())
		}
		version, _ := strconv.Atoi(match[1])
		if version != len(out)+1 {
			return nil, fmt.Errorf("%w: %s: %s/%s: want version %04d next", ErrMigration, m.Module, d, e.Name(), len(out)+1)
		}
		b, err := fs.ReadFile(m.FS, path.Join(string(d), e.Name()))
		if err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrMigration, m.Module, err)
		}
		sum := sha256.Sum256(b)
		out = append(out, Migration{Version: version, Name: match[2], SQL: string(b), Checksum: hex.EncodeToString(sum[:])})
	}
	return out, nil
}

var moduleName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func validModule(name string) bool { return moduleName.MatchString(name) }

// Check reports whether m's two engines list the same migrations, so a
// module's unit test can catch one written for PostgreSQL only.
func Check(m Migrations) error {
	pg, err := Load(m, Postgres)
	if err != nil {
		return err
	}
	lite, err := Load(m, SQLite)
	if err != nil {
		return err
	}
	name := func(ms []Migration) []string {
		out := make([]string, len(ms))
		for i, x := range ms {
			out[i] = fmt.Sprintf("%04d_%s", x.Version, x.Name)
		}
		return out
	}
	if !slices.Equal(name(pg), name(lite)) {
		return fmt.Errorf("%w: %s: postgres has %v, sqlite has %v", ErrMigration, m.Module, name(pg), name(lite))
	}
	return nil
}

// historyTable records what has been applied, per module, so modules number
// their migrations independently.
const historyTable = `CREATE TABLE IF NOT EXISTS schema_migrations (
	module     TEXT    NOT NULL,
	version    INTEGER NOT NULL,
	name       TEXT    NOT NULL,
	checksum   TEXT    NOT NULL,
	applied_at TEXT    NOT NULL,
	PRIMARY KEY (module, version)
)`

// migrationLock is the PostgreSQL advisory lock key that serialises
// migrators, so two replicas starting together apply each file once. Its
// value is arbitrary but must never change between releases.
const migrationLock = 7_302_511_946_021_118_001

// Migrate applies m's migrations the database lacks, each in a transaction
// of its own with its history row, and returns those it applied. It refuses
// when an applied migration's file has changed, or the database has one
// this build doesn't know (a newer release ran against it).
func (db *DB) Migrate(ctx context.Context, m Migrations) ([]Migration, error) {
	files, err := Load(m, db.dialect)
	if err != nil {
		return nil, err
	}
	var applied []Migration
	for _, f := range files {
		ran := false
		err := db.Tx(ctx, func(ctx context.Context) error {
			if db.dialect == Postgres {
				if _, err := db.Exec(ctx, "SELECT pg_advisory_xact_lock(?)", int64(migrationLock)); err != nil {
					return fmt.Errorf("lock: %w", err)
				}
			}
			if _, err := db.Exec(ctx, historyTable); err != nil {
				return fmt.Errorf("history table: %w", err)
			}
			done, err := db.history(ctx, m.Module)
			if err != nil {
				return err
			}
			if err := compare(m.Module, files, done); err != nil {
				return err
			}
			if _, ok := done[f.Version]; ok {
				return nil // another migrator applied it while this one waited
			}
			if _, err := db.Q(ctx).ExecContext(ctx, f.SQL); err != nil {
				return fmt.Errorf("%w: %s %04d_%s: %w", ErrMigration, m.Module, f.Version, f.Name, err)
			}
			_, err = db.Exec(ctx,
				"INSERT INTO schema_migrations (module, version, name, checksum, applied_at) VALUES (?, ?, ?, ?, ?)",
				m.Module, f.Version, f.Name, f.Checksum, time.Now().UTC().Format(time.RFC3339))
			ran = err == nil
			return err
		})
		if err != nil {
			return applied, err
		}
		if ran {
			applied = append(applied, f)
		}
	}
	return applied, nil
}

// compare refuses a history the files can't continue: an applied file that
// changed, or an applied version past the last file.
func compare(module string, files []Migration, done map[int]record) error {
	for v, d := range done {
		if v > len(files) {
			return fmt.Errorf("%w: %s is at version %04d_%s, newer than this build's %04d; run a newer release",
				ErrMigration, module, v, d.Name, len(files))
		}
		if f := files[v-1]; f.Checksum != d.Checksum {
			return fmt.Errorf("%w: %s %04d_%s was changed after it was applied; add a new migration instead",
				ErrMigration, module, v, f.Name)
		}
	}
	return nil
}

// record is one history row.
type record struct {
	Name, Checksum, AppliedAt string
}

// history is what has been applied for module, by version.
func (db *DB) history(ctx context.Context, module string) (map[int]record, error) {
	rows, err := db.Query(ctx,
		"SELECT version, name, checksum, applied_at FROM schema_migrations WHERE module = ?", module)
	if err != nil {
		return nil, fmt.Errorf("read history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	done := map[int]record{}
	for rows.Next() {
		var v int
		var r record
		if err := rows.Scan(&v, &r.Name, &r.Checksum, &r.AppliedAt); err != nil {
			return nil, fmt.Errorf("read history: %w", err)
		}
		done[v] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read history: %w", err)
	}
	return done, nil
}

// Status lists m's migrations and whether each has been applied, without
// changing the database.
func (db *DB) Status(ctx context.Context, m Migrations) ([]Status, error) {
	files, err := Load(m, db.dialect)
	if err != nil {
		return nil, err
	}
	exists, err := db.historyExists(ctx)
	if err != nil {
		return nil, err
	}
	done := map[int]record{}
	if exists {
		if done, err = db.history(ctx, m.Module); err != nil {
			return nil, err
		}
		if err := compare(m.Module, files, done); err != nil {
			return nil, err
		}
	}
	out := make([]Status, len(files))
	for i, f := range files {
		d, ok := done[f.Version]
		out[i] = Status{Module: m.Module, Version: f.Version, Name: f.Name, Applied: ok, AppliedAt: d.AppliedAt}
	}
	return out, nil
}

func (db *DB) historyExists(ctx context.Context) (bool, error) {
	q := "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'"
	if db.dialect == Postgres {
		q = "SELECT count(*) FROM information_schema.tables " +
			"WHERE table_schema = current_schema() AND table_name = 'schema_migrations'"
	}
	var n int
	if err := db.QueryRow(ctx, q).Scan(&n); err != nil {
		return false, fmt.Errorf("read history: %w", err)
	}
	return n > 0, nil
}
