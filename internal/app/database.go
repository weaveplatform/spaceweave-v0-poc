package app

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/weaveplatform/spaceweave/internal/app/config"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

// Schemas are the migrations of every module that keeps tables in the
// database, applied in this order by serve at start-up and by
// `spaceweave migrate up`.
var Schemas = []sqldb.Migrations{}

// OpenDatabase opens c's database and applies the migrations in schemas it
// lacks, logging each one.
func OpenDatabase(ctx context.Context, c config.Config, schemas []sqldb.Migrations, log *slog.Logger) (*sqldb.DB, error) {
	db, err := sqldb.Open(ctx, c.DatabaseURL())
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	for _, m := range schemas {
		applied, err := db.Migrate(ctx, m)
		for _, a := range applied {
			log.Info("migrated", "module", m.Module, "version", a.Version, "name", a.Name)
		}
		if err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("database %s: %w", db, err)
		}
	}
	return db, nil
}
