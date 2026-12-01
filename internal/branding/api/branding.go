// Package api publishes the Branding module's contracts: the brand the page
// shows (its name, logos and themes) and the operator's changes to it.
package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Mode is whether a theme is light or dark.
type Mode string

// The modes. They are the values of data-theme-mode in js/brand/theme.js.
const (
	Light Mode = "light"
	Dark  Mode = "dark"
)

// LogoKind names a logo slot.
type LogoKind string

// The logo slots: the masthead's full logo, the compact icon shown on narrow
// screens, and the browser tab's favicon (the icon stands in when unset).
const (
	LogoFull LogoKind = "full"
	LogoIcon LogoKind = "icon"
	Favicon  LogoKind = "favicon"
)

// LogoKinds are every slot, in a fixed order.
var LogoKinds = []LogoKind{LogoFull, LogoIcon, Favicon}

// Theme is a named palette for one mode. Tokens map a token name (core.Tokens)
// to its CSS value.
type Theme struct {
	ID     string            `json:"id"`
	Title  string            `json:"title"`
	Mode   Mode              `json:"mode"`
	Tokens map[string]string `json:"tokens,omitempty"`
}

// Support is where the page sends people for help.
type Support struct {
	URL   string `json:"url"`
	Label string `json:"label,omitempty"`
}

// Logo is an uploaded image, held in the blob store under its SHA-256.
type Logo struct {
	SHA256 string `json:"sha256"`
	Type   string `json:"type"`
	Size   int64  `json:"size"`
}

// Brand is everything a brand sets. Empty fields keep Spaceweave's own.
type Brand struct {
	Name         string            `json:"name,omitempty"`
	Tagline      string            `json:"tagline,omitempty"`
	Organization string            `json:"organization,omitempty"`
	Support      *Support          `json:"support,omitempty"`
	Themes       []Theme           `json:"themes,omitempty"`
	DefaultLight string            `json:"defaultLight,omitempty"`
	DefaultDark  string            `json:"defaultDark,omitempty"`
	Logos        map[LogoKind]Logo `json:"logos,omitempty"`
}

// Source says where the brand in force came from.
type Source string

// The sources, most specific first: an operator's edit overrides the
// configuration, which overrides Spaceweave's own brand.
const (
	Edited  Source = "edited"
	Config  Source = "config"
	Builtin Source = "builtin"
)

// Settings is the brand in force and what may be done with it. Version
// changes whenever the brand does; an edit names the version it was made
// against.
type Settings struct {
	Brand    Brand
	Source   Source
	Editable bool
	Version  string
}

// Service reads the brand. Logo and Asset return ErrNotFound for a slot
// that is empty or a digest that isn't one of the current brand's logos, so
// the asset route never serves anything else from the blob store.
type Service interface {
	Get(ctx context.Context) (Settings, error)
	CSS(ctx context.Context) ([]byte, error)
	Logo(ctx context.Context, kind LogoKind) (io.ReadSeekCloser, Logo, error)
	Asset(ctx context.Context, sha256 string) (io.ReadSeekCloser, Logo, error)
}

// Editor changes the brand. Every change but Reset names the version it was
// made against and fails with ErrStale if the brand has moved on; all fail
// with ErrNotEditable when the configuration freezes branding.
type Editor interface {
	// Save replaces everything but the logos, which are kept.
	Save(ctx context.Context, basedOn string, b Brand) (Settings, error)
	PutLogo(ctx context.Context, basedOn string, kind LogoKind, r io.Reader) (Settings, error)
	RemoveLogo(ctx context.Context, basedOn string, kind LogoKind) (Settings, error)
	// Reset drops the edits, returning to the configured brand.
	Reset(ctx context.Context) (Settings, error)
}

// Errors.
var (
	ErrNotFound    = errors.New("branding: not found")
	ErrStale       = errors.New("branding: the brand has changed since")
	ErrNotEditable = errors.New("branding: branding is set by the configuration and cannot be changed here")
	ErrInvalid     = errors.New("branding: invalid brand")
	ErrTooLarge    = errors.New("branding: logo too large")
)

// InvalidError lists every problem with a brand or a logo, so a form can show
// them all at once.
type InvalidError struct{ Problems []string }

func (e *InvalidError) Error() string {
	return fmt.Sprintf("%v: %s", ErrInvalid, strings.Join(e.Problems, "; "))
}

// Is makes errors.Is(err, ErrInvalid) true.
func (e *InvalidError) Is(target error) bool { return target == ErrInvalid }

// View is Settings as the product and operator APIs send it (the Branding
// schema): the brand, with each logo as a link the page can load.
type View struct {
	Brand
	Logos    map[LogoKind]LogoView `json:"logos"`
	Source   Source                `json:"source"`
	Editable bool                  `json:"editable"`
	Version  string                `json:"version"`
}

// LogoView is a logo as a link.
type LogoView struct {
	URL  string `json:"url"`
	Type string `json:"type"`
	Size int64  `json:"size"`
}

// View links each logo under assets, the asset route's prefix
// ("/api/v1/branding/assets/"): logos are content-addressed, so the link
// changes when the logo does and can be cached for good.
func (s Settings) View(assets string) View {
	v := View{Brand: s.Brand, Logos: map[LogoKind]LogoView{}, Source: s.Source, Editable: s.Editable, Version: s.Version}
	for k, l := range s.Brand.Logos {
		v.Logos[k] = LogoView{URL: assets + l.SHA256, Type: l.Type, Size: l.Size}
	}
	return v
}
