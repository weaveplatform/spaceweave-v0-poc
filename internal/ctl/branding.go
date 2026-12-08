package ctl

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	opclient "github.com/weaveplatform/spaceweave/pkg/client/operator"
	"github.com/weaveplatform/spaceweave/pkg/sdk"
)

// replyOnly are the keys of a branding reply that are not part of a brand,
// so `branding get` output can be edited and sent back with `set`.
var replyOnly = []string{"logos", "source", "editable"}

func branding(client clientFunc) *cobra.Command {
	root := &cobra.Command{
		Use:   "branding",
		Short: "Read the brand, and change it with operator authority",
	}
	var basedOn string
	based := func(cmd *cobra.Command) *cobra.Command {
		cmd.Flags().StringVar(&basedOn, "based-on", "",
			"the brand version the change was made against (default: the brand's current version)")
		return cmd
	}
	current := func(cmd *cobra.Command, c *sdk.Client, fromFile string) (string, error) {
		switch {
		case basedOn != "":
			return basedOn, nil
		case fromFile != "":
			return fromFile, nil
		}
		r, err := c.Operator.GetOperatorBrandingWithResponse(cmd.Context())
		if err != nil {
			return "", fmt.Errorf("read brand: %w", err)
		}
		if err := checked(r.HTTPResponse, r.Body); err != nil {
			return "", err
		}
		return r.JSON200.Version, nil
	}
	root.AddCommand(
		remote("get", "Read the brand the page shows", 0, client,
			func(cmd *cobra.Command, c *sdk.Client, _ []string) (any, error) {
				r, err := c.API.GetBrandingWithResponse(cmd.Context())
				if err != nil {
					return nil, fmt.Errorf("read brand: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			}),
		based(remote("set FILE", "Replace the brand's identity and themes from JSON ('-' for stdin); logos are kept", 1, client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				brand, version, err := brandFile(cmd, args[0])
				if err != nil {
					return nil, err
				}
				v, err := current(cmd, c, version)
				if err != nil {
					return nil, err
				}
				r, err := c.Operator.SaveBrandingWithResponse(cmd.Context(), opclient.BrandingRequest{BasedOn: v, Brand: brand})
				if err != nil {
					return nil, fmt.Errorf("save brand: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			})),
		based(remote("logo SLOT FILE", "Upload a PNG, WebP, ICO or SVG logo into full, icon or favicon ('-' for stdin)", 2, client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				kind := sdk.LogoKind(args[0])
				if !kind.Valid() {
					return nil, fmt.Errorf("%w: the logo slot must be full, icon or favicon", ErrUsage)
				}
				in, _, err := input(cmd, args[1], "logo")
				if err != nil {
					return nil, err
				}
				defer in.Close() //nolint:errcheck // read-only input
				v, err := current(cmd, c, "")
				if err != nil {
					return nil, err
				}
				return c.PutLogo(cmd.Context(), v, kind, in) //nolint:wrapcheck // the SDK names the request
			})),
		based(remote("remove-logo SLOT", "Empty a logo slot", 1, client,
			func(cmd *cobra.Command, c *sdk.Client, args []string) (any, error) {
				kind := sdk.LogoKind(args[0])
				if !kind.Valid() {
					return nil, fmt.Errorf("%w: the logo slot must be full, icon or favicon", ErrUsage)
				}
				v, err := current(cmd, c, "")
				if err != nil {
					return nil, err
				}
				r, err := c.Operator.RemoveBrandingLogoWithResponse(cmd.Context(), opclient.RemoveBrandingLogoParamsKind(kind),
					&opclient.RemoveBrandingLogoParams{BasedOn: v})
				if err != nil {
					return nil, fmt.Errorf("remove logo: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			})),
		remote("reset", "Drop the operators' edits, returning to the configured brand", 0, client,
			func(cmd *cobra.Command, c *sdk.Client, _ []string) (any, error) {
				r, err := c.Operator.ResetBrandingWithResponse(cmd.Context())
				if err != nil {
					return nil, fmt.Errorf("reset brand: %w", err)
				}
				return r.JSON200, checked(r.HTTPResponse, r.Body)
			}),
	)
	return root
}

// brandFile reads a brand: a BrandInput, or a `branding get` reply whose
// version becomes the default basedOn.
func brandFile(cmd *cobra.Command, file string) (opclient.BrandInput, string, error) {
	in, _, err := input(cmd, file, "brand.json")
	if err != nil {
		return opclient.BrandInput{}, "", err
	}
	defer in.Close() //nolint:errcheck // read-only input
	data, err := io.ReadAll(in)
	if err != nil {
		return opclient.BrandInput{}, "", fmt.Errorf("read brand: %w", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return opclient.BrandInput{}, "", fmt.Errorf("%w: the brand must be one JSON object", ErrUsage)
	}
	var version string
	if raw, ok := fields["version"]; ok {
		if err := json.Unmarshal(raw, &version); err != nil {
			return opclient.BrandInput{}, "", fmt.Errorf("%w: brand version: %w", ErrUsage, err)
		}
		delete(fields, "version")
	}
	for _, k := range replyOnly {
		delete(fields, k)
	}
	rest, _ := json.Marshal(fields) //nolint:errchkjson // re-encoding values just decoded
	var brand opclient.BrandInput
	dec := json.NewDecoder(bytes.NewReader(rest))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&brand); err != nil {
		return opclient.BrandInput{}, "", fmt.Errorf("%w: brand JSON: %w", ErrUsage, err)
	}
	return brand, version, nil
}
