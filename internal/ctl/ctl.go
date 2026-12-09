// Package ctl implements the remote spaceweavectl client using only the public SDK.
package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/weaveplatform/spaceweave/internal/platform/buildinfo"
	"github.com/weaveplatform/spaceweave/pkg/client/api"
	"github.com/weaveplatform/spaceweave/pkg/sdk"
)

// ErrUsage distinguishes invalid commands from failed remote operations.
var ErrUsage = errors.New("invalid command input")

// errNoFurniture is a layout file that is an object without a furniture
// array: probably the wrong file, which publishing would empty the floor of.
var errNoFurniture = errors.New("no furniture array")

// App supplies process I/O and optional client substitutions.
type App struct {
	Stdin      io.Reader
	Stdout     io.Writer
	Stderr     io.Writer
	Getenv     func(string) (string, bool)
	HTTPClient *http.Client
}

// Execute returns zero for success, one for runtime failures, two for usage.
func Execute(ctx context.Context, app App, args []string) int {
	//nolint:contextcheck // Cobra passes ctx to callbacks through ExecuteContext below.
	root := New(app)
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	_, _ = fmt.Fprintln(root.ErrOrStderr(), err)
	if errors.Is(err, ErrUsage) || errors.Is(err, sdk.ErrEndpoint) ||
		errors.Is(err, sdk.ErrInput) ||
		strings.HasPrefix(err.Error(), "unknown command ") {
		return 2
	}
	return 1
}

// New constructs a fresh command tree. The token comes from
// SPACEWEAVECTL_TOKEN, or the credentials file `login` saved it to, never
// from an argument, so it does not appear in shell history or the process
// list.
func New(app App) *cobra.Command {
	getenv := app.Getenv
	if getenv == nil {
		getenv = os.LookupEnv
	}
	endpoint, _ := getenv("SPACEWEAVECTL_ENDPOINT")
	if endpoint == "" {
		endpoint = "http://127.0.0.1:8000"
	}
	root := &cobra.Command{
		Use: "spaceweavectl", Short: "Call a SpaceWeave server through its public APIs",
		SilenceUsage: true, SilenceErrors: true,
	}
	root.SetIn(app.Stdin)
	root.SetOut(app.Stdout)
	root.SetErr(app.Stderr)
	root.SetFlagErrorFunc(
		func(_ *cobra.Command, err error) error { return fmt.Errorf("%w: %w", ErrUsage, err) },
	)
	root.PersistentFlags().
		StringVar(&endpoint, "endpoint", endpoint, "server origin (SPACEWEAVECTL_ENDPOINT)")
	creds := credentials{file: credentialsFile(getenv)}
	withTokenAnd := func(token string, extra ...sdk.Option) (*sdk.Client, error) {
		options := []sdk.Option{sdk.WithToken(token)}
		if app.HTTPClient != nil {
			options = append(options, sdk.WithHTTPClient(app.HTTPClient))
		}
		return sdk.New(
			endpoint,
			append(options, extra...)...) //nolint:wrapcheck // SDK errors are the command's public errors
	}
	// login takes a one-argument function, so withToken keeps that shape.
	withToken := func(token string) (*sdk.Client, error) { return withTokenAnd(token) }
	client := func(extra ...sdk.Option) (*sdk.Client, error) {
		if v, _ := getenv("SPACEWEAVECTL_OPERATOR_TOKEN"); v != "" {
			return nil, fmt.Errorf("%w: SPACEWEAVECTL_OPERATOR_TOKEN is retired; one personal or "+
				"application token in SPACEWEAVECTL_TOKEN now serves both APIs", ErrUsage)
		}
		token, _ := getenv("SPACEWEAVECTL_TOKEN")
		if token == "" {
			saved, err := creds.token(endpoint)
			if err != nil {
				return nil, err
			}
			token = saved
		}
		return withTokenAnd(token, extra...)
	}
	root.AddCommand(
		command(
			"version",
			"Print this client's build version",
			0,
			func(cmd *cobra.Command, _ []string) error {
				return show(cmd, map[string]string{"version": buildinfo.Version()})
			},
		),
		remote(
			"info",
			"Read product capabilities",
			0,
			client,
			func(cmd *cobra.Command, c *sdk.Client, _ []string) (any, error) {
				r, err := c.API.GetInfoWithResponse(cmd.Context())
				if err != nil {
					return nil, fmt.Errorf("read info: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			},
		),
		floorplans(client),
		profiles(client),
		branding(client),
		places(client),
		organisation(client),
		sites(client),
		buildings(client),
		floors(client),
		operator(client),
		login(&endpoint, creds, withToken),
		logout(&endpoint, creds),
		remote("whoami", "Show who the token belongs to and what it may do", 0, client,
			func(cmd *cobra.Command, c *sdk.Client, _ []string) (any, error) { return me(cmd.Context(), c) }),
		tokens(client),
		users(client),
	)
	return root
}

// clientFunc builds the SDK client. Extra options follow the command's
// own, so a command can override one, such as a timeout.
type clientFunc func(extra ...sdk.Option) (*sdk.Client, error)

// checked is the Problem a generated call's response carries, if any.
func checked(resp *http.Response, body []byte) error {
	return sdk.Check(resp, body) //nolint:wrapcheck // the Problem is the command's error
}

func me(ctx context.Context, c *sdk.Client) (*api.Me, error) {
	r, err := c.API.GetMeWithResponse(ctx)
	if err != nil {
		return nil, fmt.Errorf("who am I: %w", err)
	}
	return r.JSON200, checked(r.HTTPResponse, r.Body)
}

// The review actions, each its own operation.
const (
	approve = "approve"
	reject  = "reject"
	retry   = "retry"
	retrace = "retrace"
)

func review(ctx context.Context, c *sdk.Client, id, action, note string) (*api.ReviewReply, error) {
	body := api.ReviewRequest{Note: &note}
	var resp *http.Response
	var data []byte
	var reply *api.ReviewReply
	switch action {
	case approve:
		r, err := c.API.ApproveFloorplanWithResponse(ctx, id, nil, body)
		if err != nil {
			return nil, fmt.Errorf("approve: %w", err)
		}
		resp, data, reply = r.HTTPResponse, r.Body, r.JSON200
	case reject:
		r, err := c.API.RejectFloorplanWithResponse(ctx, id, nil, body)
		if err != nil {
			return nil, fmt.Errorf("reject: %w", err)
		}
		resp, data, reply = r.HTTPResponse, r.Body, r.JSON200
	case retry:
		r, err := c.API.RetryFloorplanWithResponse(ctx, id, nil, body)
		if err != nil {
			return nil, fmt.Errorf("retry: %w", err)
		}
		resp, data, reply = r.HTTPResponse, r.Body, r.JSON200
	default:
		r, err := c.API.RetraceFloorplanWithResponse(ctx, id, nil, body)
		if err != nil {
			return nil, fmt.Errorf("retrace: %w", err)
		}
		resp, data, reply = r.HTTPResponse, r.Body, r.JSON200
	}
	return reply, checked(resp, data)
}

func getFloorplan(ctx context.Context, c *sdk.Client, id string) (*api.Floorplan, error) {
	r, err := c.API.GetFloorplanWithResponse(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("read floorplan: %w", err)
	}
	return r.JSON200, checked(r.HTTPResponse, r.Body)
}

func command(
	use, short string,
	nargs int,
	run func(*cobra.Command, []string) error,
) *cobra.Command {
	return &cobra.Command{
		Use: use, Short: short,
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.ExactArgs(nargs)(cmd, args); err != nil {
				return fmt.Errorf("%w: %w", ErrUsage, err)
			}
			return nil
		},
		RunE: run,
	}
}

func remote(use, short string, nargs int, client clientFunc,
	call func(*cobra.Command, *sdk.Client, []string) (any, error),
) *cobra.Command {
	return command(use, short, nargs, func(cmd *cobra.Command, args []string) error {
		c, err := client()
		if err != nil {
			return err
		}
		value, err := call(cmd, c, args)
		if err != nil {
			return err
		}
		return show(cmd, value)
	})
}

func show(cmd *cobra.Command, value any) error {
	encoder := json.NewEncoder(cmd.OutOrStdout())
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return fmt.Errorf("write output: %w", err)
	}
	return nil
}

func floorplans(client clientFunc) *cobra.Command {
	root := &cobra.Command{Use: "floorplans", Short: "Import, query and review floorplans"}
	var limit int
	var cursor string
	var all bool
	list := remote("list", "List one page or all floorplans", 0, client,
		func(cmd *cobra.Command, c *sdk.Client, _ []string) (any, error) {
			params := &api.ListFloorplansParams{}
			if cmd.Flags().Changed("limit") {
				params.Limit = &limit
			}
			if cmd.Flags().Changed("cursor") {
				params.Cursor = &cursor
			}
			if !all {
				r, err := c.API.ListFloorplansWithResponse(cmd.Context(), params)
				if err != nil {
					return nil, fmt.Errorf("list floorplans: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			}
			plans := []api.Floorplan{}
			for plan, err := range c.Floorplans(cmd.Context(), params) {
				if err != nil {
					return nil, err //nolint:wrapcheck // the SDK names the request
				}
				plans = append(plans, plan)
			}
			return plans, nil
		})
	list.Flags().IntVar(&limit, "limit", 50, "maximum floorplans per page")
	list.Flags().StringVar(&cursor, "cursor", "", "opaque continuation cursor")
	list.Flags().BoolVar(&all, "all", false, "follow pages until completion")
	root.AddCommand(
		list,
		remote(
			"get ID",
			"Read a floorplan",
			1,
			client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				return getFloorplan(cmd.Context(), c, args[0])
			},
		),
		upload(client),
		remote("processing ID", "Read floorplan processing status", 1, client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				r, err := c.API.GetFloorplanProcessingWithResponse(cmd.Context(), args[0])
				if err != nil {
					return nil, fmt.Errorf("read processing: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			}),
		files(client),
		download(client, false),
		download(client, true),
		edits(client),
		remote("delete ID", "Delete a floorplan and all its files", 1, client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				r, err := c.API.DeleteFloorplanWithResponse(cmd.Context(), args[0], nil)
				if err != nil {
					return nil, fmt.Errorf("delete floorplan: %w", err)
				}
				return map[string]string{"deleted": args[0]}, checked(r.HTTPResponse, r.Body)
			}),
	)
	for _, action := range []string{approve, reject, retry, retrace} {
		var note string
		cmd := remote(action+" ID", "Apply an explicit floorplan review action", 1, client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				return review(cmd.Context(), c, args[0], action, note)
			})
		cmd.Flags().StringVar(&note, "note", "", "review note")
		root.AddCommand(cmd)
	}
	return root
}

// edits saves, publishes and discards layout edits. FILE holds the layout
// as a JSON array of furniture items, or as an object with a furniture
// array, such as the edit artifact: so a saved edit can be downloaded,
// changed and published, and its basedOn goes with it.
func edits(client clientFunc) *cobra.Command {
	root := &cobra.Command{Use: "edit", Short: "Save, publish or discard a floorplan's layout edit"}
	send := func(use, short string, publish bool) *cobra.Command {
		var basedOn string
		cmd := remote(use+" ID FILE", short+" ('-' for stdin)", 2, client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				edit, err := editRequest(cmd, c, args[0], args[1], basedOn)
				if err != nil {
					return nil, err
				}
				if publish {
					r, err := c.API.PublishFloorplanEditWithResponse(cmd.Context(), args[0], nil, edit)
					if err != nil {
						return nil, fmt.Errorf("publish edit: %w", err)
					}
					return r.JSON200, checked(r.HTTPResponse, r.Body)
				}
				r, err := c.API.SaveFloorplanEditWithResponse(cmd.Context(), args[0], nil, edit)
				if err != nil {
					return nil, fmt.Errorf("save edit: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			})
		cmd.Flags().StringVar(&basedOn, "based-on", "",
			"the floorplan's updatedAt the edit began from (default: FILE's basedOn, else the floorplan's current updatedAt)")
		return cmd
	}
	root.AddCommand(
		send("save", "Keep a layout as the floorplan's unpublished working copy", false),
		send("publish", "Make a layout the floorplan's model and approve it", true),
		remote("discard ID", "Drop the floorplan's unpublished layout edit", 1, client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				r, err := c.API.DiscardFloorplanEditWithResponse(cmd.Context(), args[0], nil)
				if err != nil {
					return nil, fmt.Errorf("discard edit: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			}),
	)
	return root
}

func editRequest(cmd *cobra.Command, c *sdk.Client, id, file, basedOn string) (api.EditRequest, error) {
	in, _, err := input(cmd, file, "layout")
	if err != nil {
		return api.EditRequest{}, err
	}
	defer in.Close() //nolint:errcheck // read-only input
	data, err := io.ReadAll(in)
	if err != nil {
		return api.EditRequest{}, fmt.Errorf("read layout: %w", err)
	}
	var edit api.EditRequest
	var fromFile struct {
		BasedOn   *time.Time          `json:"basedOn"`
		Furniture []api.FurnitureItem `json:"furniture"`
	}
	trimmed := strings.TrimSpace(string(data))
	switch {
	case strings.HasPrefix(trimmed, "["):
		err = json.Unmarshal(data, &edit.Furniture)
	default:
		if err = json.Unmarshal(data, &fromFile); err == nil && fromFile.Furniture == nil {
			err = errNoFurniture
		}
		edit.Furniture = fromFile.Furniture
	}
	if err != nil {
		return api.EditRequest{}, fmt.Errorf("%w: layout: %w", ErrUsage, err)
	}
	switch {
	case basedOn != "":
		if edit.BasedOn, err = time.Parse(time.RFC3339Nano, basedOn); err != nil {
			return api.EditRequest{}, fmt.Errorf("%w: --based-on: %w", ErrUsage, err)
		}
	case fromFile.BasedOn != nil:
		edit.BasedOn = *fromFile.BasedOn
	default:
		plan, err := getFloorplan(cmd.Context(), c, id)
		if err != nil {
			return api.EditRequest{}, err
		}
		edit.BasedOn = plan.UpdatedAt
	}
	return edit, nil
}

func input(cmd *cobra.Command, file, name string) (io.ReadCloser, string, error) {
	if file == "-" {
		if name == "" {
			return nil, "", fmt.Errorf("%w: --name is required for an upload from stdin", ErrUsage)
		}
		return io.NopCloser(cmd.InOrStdin()), name, nil
	}
	f, err := os.Open(file) //nolint:gosec // explicit local input path supplied by the CLI user
	if err != nil {
		return nil, "", fmt.Errorf("read input: %w", err)
	}
	if name == "" {
		name = filepath.Base(file)
	}
	return f, name, nil
}

func upload(client clientFunc) *cobra.Command {
	var name string
	cmd := remote("upload FILE", "Stream a drawing to the server ('-' for stdin)", 1, client,
		func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
			file, filename, err := input(cmd, args[0], name)
			if err != nil {
				return nil, err
			}
			defer file.Close() //nolint:errcheck // read-only input
			//nolint:wrapcheck // the SDK names the request
			return c.UploadFloorplan(cmd.Context(), filename, file)
		})
	cmd.Flags().StringVar(&name, "name", "", "uploaded file name (required for stdin)")
	return cmd
}

func files(client clientFunc) *cobra.Command {
	root := &cobra.Command{Use: "files", Short: "Manage attached floorplan files"}
	var name, role string
	attach := remote("attach ID FILE", "Stream a space plan or reference attachment", 2, client,
		func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
			file, filename, err := input(cmd, args[1], name)
			if err != nil {
				return nil, err
			}
			defer file.Close() //nolint:errcheck // read-only input
			//nolint:wrapcheck // the SDK names the request
			return c.AttachFile(
				cmd.Context(),
				args[0],
				filename,
				api.AttachFloorplanFileMultipartBodyRole(role),
				file,
			)
		})
	attach.Flags().StringVar(&name, "name", "", "uploaded file name (required for stdin)")
	attach.Flags().StringVar(&role, "role", "reference", "reference or spaces")
	root.AddCommand(attach,
		remote("detach ID SHA", "Detach an attached file", 2, client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				r, err := c.API.DetachFloorplanFileWithResponse(cmd.Context(), args[0], args[1], nil)
				if err != nil {
					return nil, fmt.Errorf("detach file: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			}), download(client, false),
	)
	return root
}

func download(client clientFunc, artifact bool) *cobra.Command {
	var output string
	use := "download ID SHA"
	if artifact {
		use = "artifact ID KIND"
	}
	cmd := command(use, "Download bytes to stdout or --output FILE", 2,
		func(cmd *cobra.Command, args []string) error {
			c, err := client()
			if err != nil {
				return err
			}
			var response *http.Response
			if artifact {
				kind := api.GetFloorplanArtifactParamsArtifact(args[1])
				if !kind.Valid() {
					return fmt.Errorf("%w: unknown artifact %q", ErrUsage, args[1])
				}
				//nolint:bodyclose // Stream closes a failed response; a good one is closed below
				response, err = sdk.Stream(c.API.GetFloorplanArtifact(cmd.Context(), args[0], kind, nil))
			} else {
				//nolint:bodyclose // Stream closes a failed response; a good one is closed below
				response, err = sdk.Stream(c.API.DownloadFloorplanFile(cmd.Context(), args[0], args[1]))
			}
			if err != nil {
				return fmt.Errorf("download: %w", err)
			}
			defer response.Body.Close() //nolint:errcheck // response consumed below
			if output == "-" {
				if _, err := io.Copy(cmd.OutOrStdout(), response.Body); err != nil {
					return fmt.Errorf("download output: %w", err)
				}
				return nil
			}
			file, err := os.OpenFile(
				output,
				os.O_CREATE|os.O_EXCL|os.O_WRONLY,
				0o600,
			) //nolint:gosec // explicit user destination
			if err != nil {
				return fmt.Errorf("create download: %w", err)
			}
			_, copyErr := io.Copy(file, response.Body)
			closeErr := file.Close()
			if err := errors.Join(copyErr, closeErr); err != nil {
				_ = os.Remove(output)
				return fmt.Errorf("save download: %w", err)
			}
			return show(cmd, map[string]string{"path": output})
		})
	cmd.Flags().StringVar(&output, "output", "-", "destination; '-' writes bytes to stdout")
	return cmd
}

func profiles(client clientFunc) *cobra.Command {
	root := &cobra.Command{Use: "layer-profiles", Short: "Read and replace drawing layer profiles"}
	root.AddCommand(
		remote("get NAME", "Read a layer profile", 1, client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				r, err := c.API.GetLayerProfileWithResponse(cmd.Context(), args[0])
				if err != nil {
					return nil, fmt.Errorf("read layer profile: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			}),
		remote("put NAME FILE", "Replace a profile from JSON ('-' for stdin)", 2, client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				file, _, err := input(cmd, args[1], "profile.json")
				if err != nil {
					return nil, err
				}
				defer file.Close() //nolint:errcheck // read-only profile
				var profile api.LayerProfile
				decoder := json.NewDecoder(file)
				decoder.DisallowUnknownFields()
				if err := decoder.Decode(&profile); err != nil {
					return nil, fmt.Errorf("%w: profile JSON: %w", ErrUsage, err)
				}
				var extra any
				if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
					return nil, fmt.Errorf(
						"%w: profile must contain exactly one JSON object",
						ErrUsage,
					)
				}
				r, err := c.API.PutLayerProfileWithResponse(cmd.Context(), args[0], nil, profile)
				if err != nil {
					return nil, fmt.Errorf("save layer profile: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			}),
	)
	return root
}

func operator(client clientFunc) *cobra.Command {
	root := &cobra.Command{
		Use:   "operator",
		Short: "Installation diagnostics (needs system.view)",
	}
	root.AddCommand(remote(
		"runtime",
		"Read installation tracing runtime",
		0,
		client,
		func(cmd *cobra.Command, c *sdk.Client, _ []string) (any, error) {
			r, err := c.Operator.GetRuntimeWithResponse(cmd.Context())
			if err != nil {
				return nil, fmt.Errorf("read runtime: %w", err)
			}
			return r.JSON200, checked(r.HTTPResponse, r.Body)
		},
	), resources(client))
	return root
}
