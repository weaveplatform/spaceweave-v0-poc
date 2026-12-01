package cli

import (
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"

	application "github.com/weaveplatform/spaceweave/internal/app"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

func (app App) schemas() []sqldb.Migrations {
	if app.Schemas != nil {
		return app.Schemas
	}
	return application.Schemas
}

func migrateCmd(app App, f *flags) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Bring the database's tables up to date",
		Long: "The database is database.url, or SPACEWEAVE_DATABASE_URL; by default a SQLite file, " +
			".spaceweave.db, in the output folder. serve applies what is missing when it starts, so " +
			"migrate is for applying it beforehand, or seeing where a database stands.",
	}
	up := &cobra.Command{
		Use:   "up",
		Short: "Apply every migration the database lacks",
		Args:  usageArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := f.load(cmd, app)
			if err != nil {
				return err
			}
			db, err := application.OpenDatabase(cmd.Context(), c, app.schemas(), f.logger(app))
			if err != nil {
				return err //nolint:wrapcheck // names the database and the migration
			}
			_, _ = fmt.Fprintln(app.Stdout, "up to date:", db)
			return db.Close() //nolint:wrapcheck // the pool's own error
		},
	}
	status := &cobra.Command{
		Use:   "status",
		Short: "List each module's migrations and whether they are applied",
		Args:  usageArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := f.load(cmd, app)
			if err != nil {
				return err
			}
			db, err := sqldb.Open(cmd.Context(), c.DatabaseURL())
			if err != nil {
				return fmt.Errorf("database: %w", err)
			}
			defer func() { _ = db.Close() }()
			w := tabwriter.NewWriter(app.Stdout, 0, 4, 2, ' ', 0)
			_, _ = fmt.Fprintln(w, "MODULE\tVERSION\tNAME\tAPPLIED")
			for _, m := range app.schemas() {
				st, err := db.Status(cmd.Context(), m)
				if err != nil {
					return fmt.Errorf("database %s: %w", db, err)
				}
				for _, s := range st {
					at := "pending"
					if s.Applied {
						at = s.AppliedAt
					}
					_, _ = fmt.Fprintf(w, "%s\t%04d\t%s\t%s\n", s.Module, s.Version, s.Name, at)
				}
			}
			return w.Flush() //nolint:wrapcheck // stdout
		},
	}
	cmd.AddCommand(up, status)
	return cmd
}
