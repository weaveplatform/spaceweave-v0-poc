package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/weaveplatform/spaceweave/internal/app/config"
	evstore "github.com/weaveplatform/spaceweave/internal/events/store"
	identitystore "github.com/weaveplatform/spaceweave/internal/identity/store"
	"github.com/weaveplatform/spaceweave/internal/platform/outbox"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

// Schemas are the migrations of every module that keeps tables in a
// database, applied in this order by serve at start-up and by
// `spaceweave migrate up`.
var Schemas = []sqldb.Migrations{identitystore.Migrations(), outbox.Migrations(), evstore.Migrations()}

// Databases are the open databases, one per distinct URL, and which module
// keeps its tables in which.
type Databases struct {
	byURL    map[string]*sqldb.DB
	byModule map[string]*sqldb.DB
	schemas  []sqldb.Migrations
}

// ConnectDatabases opens the database of every module in schemas, once
// for each distinct URL, without changing them.
func ConnectDatabases(ctx context.Context, c config.Config, schemas []sqldb.Migrations) (*Databases, error) {
	d := &Databases{byURL: map[string]*sqldb.DB{}, byModule: map[string]*sqldb.DB{}, schemas: schemas}
	for _, m := range schemas {
		url := c.DatabaseURLFor(m.Module)
		db, ok := d.byURL[url]
		if !ok {
			var err error
			if db, err = sqldb.Open(ctx, url); err != nil {
				_ = d.Close()
				return nil, fmt.Errorf("database for %s: %w", m.Module, err)
			}
			d.byURL[url] = db
		}
		d.byModule[m.Module] = db
	}
	return d, nil
}

// OpenDatabases connects and applies every module's missing migrations,
// logging each one.
func OpenDatabases(ctx context.Context, c config.Config, schemas []sqldb.Migrations, log *slog.Logger) (*Databases, error) {
	d, err := ConnectDatabases(ctx, c, schemas)
	if err != nil {
		return nil, err
	}
	for _, m := range schemas {
		db := d.byModule[m.Module]
		applied, err := db.Migrate(ctx, m)
		for _, a := range applied {
			log.Info("migrated", "module", m.Module, "version", a.Version, "name", a.Name, "database", db.String())
		}
		if err != nil {
			_ = d.Close()
			return nil, fmt.Errorf("database %s: %w", db, err)
		}
	}
	return d, nil
}

// For is the database module keeps its tables in, or nil for a module
// without any.
func (d *Databases) For(module string) *sqldb.DB { return d.byModule[module] }

// Schemas are the modules d was opened for.
func (d *Databases) Schemas() []sqldb.Migrations { return d.schemas }

// Close closes every database.
func (d *Databases) Close() error {
	errs := make([]error, 0, len(d.byURL))
	for _, db := range d.byURL {
		errs = append(errs, db.Close())
	}
	return errors.Join(errs...)
}
