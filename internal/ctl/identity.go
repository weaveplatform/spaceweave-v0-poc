package ctl

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/weaveplatform/spaceweave/pkg/client/api"
	opclient "github.com/weaveplatform/spaceweave/pkg/client/operator"
	"github.com/weaveplatform/spaceweave/pkg/sdk"
)

// credentials are the tokens `login` saved, by server origin, in a file
// only its owner can read.
type credentials struct {
	file string
}

// credentialsFile is $XDG_CONFIG_HOME/spaceweave/credentials, or
// ~/.config/spaceweave/credentials.
func credentialsFile(getenv func(string) (string, bool)) string {
	if dir, _ := getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "spaceweave", "credentials")
	}
	home, _ := getenv("HOME")
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "spaceweave", "credentials")
}

func (c credentials) read() (map[string]string, error) {
	out := map[string]string{}
	if c.file == "" {
		return out, nil
	}
	data, err := os.ReadFile(c.file)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("credentials: %w", err)
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("credentials %s: %w", c.file, err)
	}
	return out, nil
}

func (c credentials) token(endpoint string) (string, error) {
	all, err := c.read()
	return all[strings.TrimRight(endpoint, "/")], err
}

func (c credentials) save(endpoint, token string) error {
	if c.file == "" {
		return fmt.Errorf("%w: set HOME or XDG_CONFIG_HOME to save a token", ErrUsage)
	}
	all, err := c.read()
	if err != nil {
		return err
	}
	if token == "" {
		delete(all, strings.TrimRight(endpoint, "/"))
	} else {
		all[strings.TrimRight(endpoint, "/")] = token
	}
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return fmt.Errorf("credentials: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(c.file), 0o700); err != nil {
		return fmt.Errorf("credentials: %w", err)
	}
	// Written beside and renamed over, so a failure never leaves half a
	// file; created 0600 so the token is never readable by others, even
	// for a moment.
	tmp := c.file + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("credentials: %w", err)
	}
	if err := os.Rename(tmp, c.file); err != nil {
		return fmt.Errorf("credentials: %w", err)
	}
	return nil
}

// login reads a token from stdin, so it never appears in shell history or
// the process list, checks it with the server, and saves it.
func login(endpoint *string, creds credentials, client func(token string) (*sdk.Client, error)) *cobra.Command {
	return &cobra.Command{
		Use:   "login",
		Short: "Save a personal or application token for this server",
		Long: "Paste a token made on the admin page (Access, then API tokens, or your own tokens). " +
			"It is read from standard input, checked with the server, and saved for this endpoint " +
			"in ~/.config/spaceweave/credentials, readable only by you. SPACEWEAVECTL_TOKEN, when " +
			"set, is used instead.",
		Args: usageArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, _ = fmt.Fprint(cmd.ErrOrStderr(), "Token: ")
			line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
			token := strings.TrimSpace(line)
			if token == "" {
				return fmt.Errorf("%w: no token given (%w)", ErrUsage, err)
			}
			c, err := client(token)
			if err != nil {
				return err
			}
			who, err := me(cmd.Context(), c)
			if err != nil {
				return err
			}
			if err := creds.save(*endpoint, token); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Signed in to %s as %s.\n", *endpoint, who.Name)
			return nil
		},
	}
}

func logout(endpoint *string, creds credentials) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Forget the saved token for this server (it still works until revoked)",
		Args:  usageArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := creds.save(*endpoint, ""); err != nil {
				return err
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Forgot the token for %s.\n", *endpoint)
			return nil
		},
	}
}

func usageArgs(n int) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) != n {
			return fmt.Errorf("%w: expected %d arguments, got %d", ErrUsage, n, len(args))
		}
		return nil
	}
}

func tokens(client clientFunc) *cobra.Command {
	root := &cobra.Command{Use: "tokens", Short: "Your personal tokens"}
	var name string
	var days int
	create := remote("create", "Issue a personal token; its secret is shown once", 0, client,
		func(cmd *cobra.Command, c *sdk.Client, _ []string) (any, error) {
			in := api.PersonalTokenRequest{Name: name}
			if cmd.Flags().Changed("expires-in-days") {
				in.ExpiresInDays = &days
			}
			r, err := c.API.CreateMyTokenWithResponse(cmd.Context(), nil, in)
			if err != nil {
				return nil, fmt.Errorf("create token: %w", err)
			}
			return r.JSON201, checked(r.HTTPResponse, r.Body)
		})
	create.Flags().StringVar(&name, "name", "", "what the token is for")
	create.Flags().IntVar(&days, "expires-in-days", 0, "days until it stops working (0: never)")
	root.AddCommand(
		remote("list", "List your personal tokens", 0, client,
			func(cmd *cobra.Command, c *sdk.Client, _ []string) (any, error) {
				r, err := c.API.ListMyTokensWithResponse(cmd.Context())
				if err != nil {
					return nil, fmt.Errorf("list tokens: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			}),
		create,
		remote("revoke", "Revoke one of your tokens; it stops working at once", 1, client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				r, err := c.API.RevokeMyTokenWithResponse(cmd.Context(), args[0], nil)
				if err != nil {
					return nil, fmt.Errorf("revoke token: %w", err)
				}
				return map[string]string{"revoked": args[0]}, checked(r.HTTPResponse, r.Body)
			}),
	)
	return root
}

func users(client clientFunc) *cobra.Command {
	root := &cobra.Command{Use: "users", Short: "People who may sign in (needs identity.manage)"}
	var q, status string
	list := remote("list", "List people", 0, client,
		func(cmd *cobra.Command, c *sdk.Client, _ []string) (any, error) {
			p := &opclient.ListUsersParams{}
			if q != "" {
				p.Q = &q
			}
			if status != "" {
				st := opclient.ListUsersParamsStatus(status)
				p.Status = &st
			}
			r, err := c.Operator.ListUsersWithResponse(cmd.Context(), p)
			if err != nil {
				return nil, fmt.Errorf("list people: %w", err)
			}
			return r.JSON200, checked(r.HTTPResponse, r.Body)
		})
	list.Flags().StringVar(&q, "query", "", "match the email or name")
	list.Flags().StringVar(&status, "status", "", "invited, active or disabled")
	var in opclient.UserInvitation
	var roles []string
	invite := remote("invite", "Invite a person; prints the code they set a password with", 0, client,
		func(cmd *cobra.Command, c *sdk.Client, _ []string) (any, error) {
			in.Roles = &roles
			r, err := c.Operator.InviteUserWithResponse(cmd.Context(), in)
			if err != nil {
				return nil, fmt.Errorf("invite: %w", err)
			}
			return r.JSON201, checked(r.HTTPResponse, r.Body)
		})
	invite.Flags().StringVar(&in.Email, "email", "", "their email address")
	invite.Flags().StringVar(&in.Name, "name", "", "their name")
	invite.Flags().StringSliceVar(&roles, "role", []string{"viewer"}, "a role to give them (repeatable)")
	setStatus := func(use, short string, to opclient.UserUpdateStatus) *cobra.Command {
		return remote(use, short, 1, client, func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
			u, err := c.Operator.GetUserWithResponse(cmd.Context(), args[0])
			if err != nil {
				return nil, fmt.Errorf("read person: %w", err)
			}
			if err := checked(u.HTTPResponse, u.Body); err != nil {
				return nil, err
			}
			r, err := c.Operator.UpdateUserWithResponse(cmd.Context(), args[0],
				&opclient.UpdateUserParams{BasedOn: u.JSON200.Version}, opclient.UserUpdate{Status: &to})
			if err != nil {
				return nil, fmt.Errorf("update person: %w", err)
			}
			return r.JSON200, checked(r.HTTPResponse, r.Body)
		})
	}
	root.AddCommand(list, invite,
		setStatus("disable", "Stop a person signing in; ends their sessions", opclient.UserUpdateStatusDisabled),
		setStatus("enable", "Let a disabled person sign in again", opclient.UserUpdateStatusActive),
		remote("reset-password", "Print a one-time code the person sets a new password with", 1, client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				r, err := c.Operator.ResetUserPasswordWithResponse(cmd.Context(), args[0])
				if err != nil {
					return nil, fmt.Errorf("reset password: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			}),
	)
	return root
}
