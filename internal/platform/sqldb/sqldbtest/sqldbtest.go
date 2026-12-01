// Package sqldbtest gives tests a database of their own: a SQLite file, or a
// fresh database on a PostgreSQL server the test binary shares.
package sqldbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/weaveplatform/spaceweave/pkg/containertest"
)

// SQLite is the URL of an empty SQLite file that goes when t ends.
func SQLite(t *testing.T) string {
	t.Helper()
	return "sqlite:" + filepath.Join(t.TempDir(), "test.db")
}

var (
	once      sync.Once
	serverDSN string
	startErr  error
)

// Postgres is the URL of an empty database, dropped when t ends, on a
// PostgreSQL server started the first time a test asks and shared by the
// rest of the binary; testcontainers' reaper removes the server when the
// binary exits. It skips t where Docker can't run Linux containers.
func Postgres(t *testing.T) string {
	t.Helper()
	containertest.RequireLinux(t)
	once.Do(func() {
		var ep containertest.PostgresEndpoint
		ep, _, startErr = containertest.RunPostgres(context.Background())
		serverDSN = ep.DSN
	})
	if startErr != nil {
		t.Fatal(startErr)
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	name := "t_" + hex.EncodeToString(b)
	admin(t, "CREATE DATABASE "+name)
	t.Cleanup(func() { admin(t, "DROP DATABASE "+name+" WITH (FORCE)") })
	u, err := url.Parse(serverDSN)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

// admin runs a statement on the server's maintenance database; CREATE and
// DROP DATABASE can't run inside the database they name.
func admin(t *testing.T, stmt string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, serverDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, stmt); err != nil {
		t.Fatal(err)
	}
}
