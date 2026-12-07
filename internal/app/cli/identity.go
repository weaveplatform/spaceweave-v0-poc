package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	application "github.com/weaveplatform/spaceweave/internal/app"
)

func identityCmd(app App, f *flags) *cobra.Command {
	cmd := &cobra.Command{Use: "identity", Short: "Recover access to this server's sign-in, or fill a new one with a demo"}
	cmd.AddCommand(demoCmd(app, f))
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
			ev, err := application.OpenEvents(dbs, f.logger(app))
			if err != nil {
				return err //nolint:wrapcheck // says which database is wrong
			}
			people, err := application.OpenIdentity(dbs, f.logger(app), ev.Publisher)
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

// DemoAccountsFile is where the demo's sign-in details go: a dotfile in
// the output folder the site never serves, readable only by its owner,
// like the setup code.
func DemoAccountsFile(output string) string { return filepath.Join(output, ".demo-accounts") }

func demoCmd(app App, f *flags) *cobra.Command {
	var expires time.Duration
	cmd := &cobra.Command{
		Use:   "demo",
		Short: "Fill a new server with places, people, policies and a token to try access on",
		Long: "Makes Acme: London (building B1, floors G and L3) and Manchester (building M1, floor G); " +
			"Sam, the organisation admin; Priya, in the london-facilities group; Raj, with an inline policy " +
			"on L3 only; Mia, read-only on Manchester who also reviews its ground floor until --expires-in " +
			"from now; a guardrail that only administrators delete floor plans; and lobby-kiosk, an " +
			"application token held to reading by its permissions boundary. " +
			"Plans already traced are shared across the floors. It refuses a server someone has set up. " +
			"Sign-in details are written to <output>/.demo-accounts, never printed.",
		Args: usageArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := f.load(cmd, app)
			if err != nil {
				return err
			}
			places, err := application.OpenWorkplace(c)
			if err != nil {
				return err //nolint:wrapcheck // names the problem with the organisation
			}
			catalogue, err := openStore(c)
			if err != nil {
				return err
			}
			entries, err := catalogue.List()
			if err != nil {
				return err //nolint:wrapcheck // names itself
			}
			plans := make([]string, 0, len(entries))
			for _, e := range entries {
				plans = append(plans, e.ID)
			}
			dbs, err := application.OpenDatabases(cmd.Context(), c, app.schemas(), f.logger(app))
			if err != nil {
				return err //nolint:wrapcheck // names the database and the migration
			}
			defer func() { _ = dbs.Close() }()
			ev, err := application.OpenEvents(dbs, f.logger(app))
			if err != nil {
				return err //nolint:wrapcheck // says which database is wrong
			}
			people, err := application.OpenIdentity(dbs, f.logger(app), ev.Publisher)
			if err != nil {
				return err //nolint:wrapcheck // says what identity lacks
			}
			// The events wait in the outbox for the server's relay.
			places.UsePublisher(ev.Publisher, f.logger(app))
			demo, err := application.SeedDemo(cmd.Context(), people, places, plans, expires, time.Now())
			if err != nil {
				return err //nolint:wrapcheck // names the step that failed
			}
			var b strings.Builder
			b.WriteString("# Demo accounts for this local server. Sign in at /login.html.\n")
			for _, a := range demo.Accounts {
				if a.Token != "" {
					fmt.Fprintf(&b, "\n%s\n  token:    %s\n  access:   %s\n", a.Name, a.Token, a.Access)
					continue
				}
				fmt.Fprintf(&b, "\n%s\n  email:    %s\n  password: %s\n  access:   %s\n", a.Name, a.Email, a.Password, a.Access)
			}
			file := DemoAccountsFile(c.Output)
			if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
				return fmt.Errorf("write %s: %w", file, err)
			}
			_ = os.Remove(application.SetupCodeFile(c)) // claimed by the demo's administrator
			_, _ = fmt.Fprintf(app.Stdout, "demo ready: %d accounts, %d plans on floors; sign-in details in %s\n",
				len(demo.Accounts), len(plans), file)
			return nil
		},
	}
	cmd.Flags().DurationVar(&expires, "expires-in", 2*time.Hour, "how long Sam's reviewer assignment lasts")
	return cmd
}
