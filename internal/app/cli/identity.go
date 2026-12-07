package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	application "github.com/weaveplatform/spaceweave/internal/app"
)

func identityCmd(app App, f *flags) *cobra.Command {
	cmd := &cobra.Command{Use: "identity", Short: "Recover access to this server's sign-in"}
	cmd.AddCommand(&cobra.Command{
		Use:   "recover EMAIL",
		Short: "Print a one-time code an administrator sets a new password with",
		Long: "For when every administrator has lost their password, or been disabled. It runs on " +
			"the server, against its database, so only someone who can already reach the server's " +
			"files can use it. The administrator opens /accept.html with the code, which works once " +
			"and for an hour; their sessions end now.",
		Args: usageArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := f.load(cmd, app)
			if err != nil {
				return err
			}
			dbs, err := application.OpenDatabases(cmd.Context(), c, app.schemas(), f.logger(app))
			if err != nil {
				return err //nolint:wrapcheck // names the database and the migration
			}
			defer func() { _ = dbs.Close() }()
			people, err := application.OpenIdentity(dbs, f.logger(app))
			if err != nil {
				return err //nolint:wrapcheck // says what identity lacks
			}
			code, err := people.Recover(cmd.Context(), args[0])
			if err != nil {
				return fmt.Errorf("recover %s: %w", args[0], err)
			}
			_, _ = fmt.Fprintf(app.Stdout, "%s\nvalid until %s; it works once.\n", code.Code, code.ExpiresAt.UTC().Format("2006-01-02 15:04 MST"))
			return nil
		},
	})
	return cmd
}
