// Package sqldb opens the application database, PostgreSQL or SQLite, and
// gives modules transactions and migrations over it.
//
// A module owns its tables (ADR 0011): it keeps its migrations embedded next
// to its store, and reaches the database only through a *DB. Transactions
// travel in the context, so a store method called inside DB.Tx joins the
// caller's transaction without the caller passing it along.
package sqldb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	msqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Dialect names the engine behind a DB.
type Dialect string

// Dialects.
const (
	Postgres Dialect = "postgres"
	SQLite   Dialect = "sqlite"
)

// Memory is the SQLite path of a private in-memory database, for tests: open
// "sqlite::memory:".
const Memory = ":memory:"

// Errors.
var (
	// ErrURL is a database URL that names no supported engine or can't be
	// parsed.
	ErrURL = errors.New("database url")
	// ErrConflict is a write that broke a unique or primary key, so the
	// store can answer "already exists" rather than a driver error when two
	// writers race for one key.
	ErrConflict = errors.New("conflict")
)

// DB is an open database pool and its dialect.
type DB struct {
	pool    *sql.DB
	dialect Dialect
	// where names the database in errors and logs without its password.
	where string
}

// Open opens the database url names and checks it answers:
//
//   - postgres://… or postgresql://… opens PostgreSQL through pgx; the
//     PG* environment variables and ~/.pgpass fill what the URL leaves out.
//   - sqlite:PATH opens (creating) the SQLite file at PATH, readable by
//     its owner only, because it holds password hashes and token digests.
//     sqlite::memory: opens a private in-memory database.
func Open(ctx context.Context, rawURL string) (*DB, error) {
	var (
		db  *DB
		err error
	)
	switch {
	case strings.HasPrefix(rawURL, "postgres://"), strings.HasPrefix(rawURL, "postgresql://"):
		db, err = openPostgres(rawURL)
	case strings.HasPrefix(rawURL, "sqlite:"):
		db, err = openSQLite(strings.TrimPrefix(rawURL, "sqlite:"))
	default:
		return nil, fmt.Errorf("%w: want postgres://… or sqlite:PATH, got %q", ErrURL, redact(rawURL))
	}
	if err != nil {
		return nil, err
	}
	if err := db.ping(ctx); err != nil {
		_ = db.pool.Close()
		return nil, fmt.Errorf("open %s: %w", db.where, err)
	}
	return db, nil
}

// busyFor bounds ping's retries, matching busy_timeout.
const busyFor = 10 * time.Second

// ping checks the database answers. A SQLite file that another connection
// is switching into WAL mode refuses with SQLITE_BUSY without waiting on
// busy_timeout, so two servers (or migrators) starting on a new file at
// once would fail; ping waits for the switch instead.
func (db *DB) ping(ctx context.Context) error {
	deadline := time.Now().Add(busyFor)
	for wait := time.Millisecond; ; wait = min(2*wait, 100*time.Millisecond) {
		err := db.pool.PingContext(ctx)
		if err == nil || !busy(err) || time.Now().After(deadline) {
			return err //nolint:wrapcheck // Open names the database
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for the database: %w", ctx.Err())
		case <-time.After(wait):
		}
	}
}

func busy(err error) bool {
	var lite *msqlite.Error
	return errors.As(err, &lite) && lite.Code()&0xff == sqlite3.SQLITE_BUSY
}

func openPostgres(rawURL string) (*DB, error) {
	cfg, err := pgx.ParseConfig(rawURL)
	if err != nil {
		// pgx's parse error can quote the URL, password and all.
		return nil, fmt.Errorf("%w: %s is not a PostgreSQL URL", ErrURL, redact(rawURL))
	}
	return &DB{
		pool:    stdlib.OpenDB(*cfg),
		dialect: Postgres,
		where:   "postgres " + cfg.Host + ":" + strconv.Itoa(int(cfg.Port)) + "/" + cfg.Database,
	}, nil
}

func openSQLite(path string) (*DB, error) {
	if path == "" {
		return nil, fmt.Errorf("%w: sqlite: needs a path", ErrURL)
	}
	if path != Memory {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return nil, fmt.Errorf("database folder: %w", err)
		}
		// SQLite would create the file with the umask's mode, usually
		// world-readable; create it first so it never is.
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600) //nolint:gosec // the configured database
		if err != nil {
			return nil, fmt.Errorf("database file: %w", err)
		}
		_ = f.Close()
	}
	pool, err := sql.Open("sqlite", sqliteDSN(path))
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", path, err)
	}
	if path == Memory {
		// Each connection to :memory: is a database of its own, so the pool
		// keeps exactly one and never retires it.
		pool.SetMaxOpenConns(1)
		pool.SetConnMaxIdleTime(0)
		pool.SetConnMaxLifetime(0)
	}
	return &DB{pool: pool, dialect: SQLite, where: "sqlite " + path}, nil
}

// sqliteDSN: WAL lets readers run beside the one writer; IMMEDIATE takes the
// write lock when a transaction begins, so two transactions that read then
// write wait for each other instead of one failing with SQLITE_BUSY halfway.
func sqliteDSN(path string) string {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(10000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Set("_txlock", "immediate")
	// A path is not URI syntax: escape it, so a "%" or "?" in it names the
	// file rather than starting an escape or the query.
	p := (&url.URL{Path: path}).EscapedPath()
	if strings.HasPrefix(p, "//") {
		p = "%2F" + p[1:] // a leading // would read as a URI authority
	}
	return "file:" + p + "?" + q.Encode()
}

// redact hides a URL's password for messages.
func redact(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.User == nil {
		if strings.Contains(rawURL, "@") {
			return "(a URL with credentials)"
		}
		return rawURL
	}
	return u.Redacted()
}

// Close closes the pool.
func (db *DB) Close() error { return db.pool.Close() } //nolint:wrapcheck // the pool's own error

// Dialect is the engine behind db.
func (db *DB) Dialect() Dialect { return db.dialect }

// String names the database without its password.
func (db *DB) String() string { return db.where }

// Queryer runs statements: the pool, or the transaction a context carries.
type Queryer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type txKey struct{}

type unit struct {
	db *DB
	tx *sql.Tx
	mu sync.Mutex
	// failed is an error some nested call returned, kept so the transaction
	// rolls back even if a caller between it and Tx dropped the error.
	failed error
}

func current(ctx context.Context, db *DB) *unit {
	if u, ok := ctx.Value(txKey{}).(*unit); ok && u.db == db {
		return u
	}
	return nil
}

// Q is what to run statements on: the transaction ctx carries, or the pool.
func (db *DB) Q(ctx context.Context) Queryer {
	if u := current(ctx, db); u != nil {
		return u.tx
	}
	return db.pool
}

// InTx reports whether ctx carries a transaction on db.
func (db *DB) InTx(ctx context.Context) bool { return current(ctx, db) != nil }

// Tx runs fn in a transaction and commits it if fn returns nil. Called inside
// another Tx on the same db, it joins that transaction instead, and an error
// from fn rolls the whole of it back.
func (db *DB) Tx(ctx context.Context, fn func(context.Context) error) error {
	if u := current(ctx, db); u != nil {
		err := fn(ctx)
		if err != nil {
			u.mu.Lock()
			u.failed = errors.Join(u.failed, err)
			u.mu.Unlock()
		}
		return err
	}
	tx, err := db.pool.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	u := &unit{db: db, tx: tx}
	err = fn(context.WithValue(ctx, txKey{}, u))
	u.mu.Lock()
	err = errors.Join(err, u.failed)
	u.mu.Unlock()
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", db.Classify(err))
	}
	return nil
}

// Rebind turns "?" placeholders into the dialect's: PostgreSQL's $1, $2…;
// SQLite takes "?" as written. A "?" inside a quoted literal is left alone.
func (d Dialect) Rebind(query string) string {
	if d != Postgres {
		return query
	}
	var b strings.Builder
	n, quoted := 0, false
	for _, r := range query {
		switch {
		case r == '\'':
			quoted = !quoted
		case r == '?' && !quoted:
			n++
			b.WriteString("$" + strconv.Itoa(n))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Rebind is db's dialect's Rebind.
func (db *DB) Rebind(query string) string { return db.dialect.Rebind(query) }

// Exec runs a statement written with "?" placeholders, in ctx's transaction
// if it has one, and turns a unique-key failure into ErrConflict.
func (db *DB) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	res, err := db.Q(ctx).ExecContext(ctx, db.Rebind(query), args...)
	return res, db.Classify(err)
}

// Query runs a query written with "?" placeholders.
func (db *DB) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	rows, err := db.Q(ctx).QueryContext(ctx, db.Rebind(query), args...)
	return rows, db.Classify(err)
}

// QueryRow runs a query for one row, written with "?" placeholders.
func (db *DB) QueryRow(ctx context.Context, query string, args ...any) *sql.Row {
	return db.Q(ctx).QueryRowContext(ctx, db.Rebind(query), args...)
}

// Classify wraps a unique or primary-key failure in ErrConflict and returns
// any other error as it is.
func (db *DB) Classify(err error) error {
	if err == nil || errors.Is(err, ErrConflict) {
		return err
	}
	if uniqueViolation(err) {
		return fmt.Errorf("%w: %w", ErrConflict, err)
	}
	return err
}

func uniqueViolation(err error) bool {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code == "23505" // unique_violation
	}
	var lite *msqlite.Error
	if errors.As(err, &lite) {
		return lite.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE ||
			lite.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY
	}
	return false
}
