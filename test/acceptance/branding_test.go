package acceptance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/cucumber/godog"
)

// The Acme brand's logo is an SVG with a script in it: served as a logo it
// must be sandboxed, never run.
const acmeLogo = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><script>alert(document.cookie)</script><rect width="10" height="10"/></svg>`

func brandingSteps(sc *godog.ScenarioContext, world func() *featureWorld) {
	sc.Step(`^a running SpaceWeave server with the Acme brand configured$`, func() error { return world().startBranded() })
	sc.Step(`^the brand is "([^"]+)" from "([^"]+)"$`, func(name, source string) error {
		return world().brandIs(name, source)
	})
	sc.Step(`^the response header "([^"]+)" is "([^"]+)"$`, func(header, want string) error {
		if got := world().header.Get(header); got != want {
			return fmt.Errorf("%s is %q, want %q", header, got, want)
		}
		return nil
	})
	sc.Step(`^the response header "([^"]+)" starts with "([^"]+)"$`, func(header, want string) error {
		if got := world().header.Get(header); !strings.HasPrefix(got, want) {
			return fmt.Errorf("%s is %q, want it to start with %q", header, got, want)
		}
		return nil
	})
	contains := func(want string) error {
		if !strings.Contains(string(world().body), want) {
			return fmt.Errorf("body lacks %q:\n%s", want, world().body)
		}
		return nil
	}
	sc.Step(`^the response body contains "([^"]+)"$`, contains)
	sc.Step(`^the response body contains '([^']+)'$`, contains)
	sc.Step(`^the page loads the brand's full logo$`, func() error { return world().fullLogo() })
	sc.Step(`^an "operator" client saves the brand '([^']*)'$`, func(brand string) error {
		return world().saveBrand(brand, false)
	})
	sc.Step(`^an "operator" client saves the brand '([^']*)' against the version before$`, func(brand string) error {
		return world().saveBrand(brand, true)
	})
}

func (w *featureWorld) startBranded() error {
	s := newAutoSite(w.t)
	logo := filepath.Join(s.dir, "logo.svg")
	if err := os.WriteFile(logo, []byte(acmeLogo), 0o600); err != nil {
		return fmt.Errorf("write logo: %w", err)
	}
	cfg := filepath.Join(s.dir, "spaceweave.yaml")
	f, err := os.OpenFile(cfg, os.O_APPEND|os.O_WRONLY, 0) //nolint:gosec // the test's own temporary site
	if err != nil {
		return fmt.Errorf("open config: %w", err)
	}
	_, err = fmt.Fprintf(f, `branding:
  name: Acme Spaces
  logos: {full: %s}
  defaultTheme: {light: acme-light}
  themes:
    - {id: acme-light, title: Acme light, mode: light, tokens: {accent: "#0a7d5a", mastheadBg: "#0b2b26"}}
`, logo)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	s.env = append(s.env, "SPACEWEAVE_API_TOKEN="+featureProductToken, "SPACEWEAVE_OPERATOR_TOKEN="+featureOperatorToken)
	w.server = serve(w.t, s)
	return nil
}

type brandReply struct {
	Name    string `json:"name"`
	Source  string `json:"source"`
	Version string `json:"version"`
	Logos   map[string]struct {
		URL string `json:"url"`
	} `json:"logos"`
}

func (w *featureWorld) brand() (brandReply, error) {
	var b brandReply
	if err := json.Unmarshal(w.body, &b); err != nil {
		return b, fmt.Errorf("decode brand: %w: %s", err, w.body)
	}
	return b, nil
}

func (w *featureWorld) brandIs(name, source string) error {
	b, err := w.brand()
	if err != nil {
		return err
	}
	if b.Name != name || b.Source != source {
		return fmt.Errorf("brand %q from %q, want %q from %q", b.Name, b.Source, name, source)
	}
	return nil
}

func (w *featureWorld) fullLogo() error {
	if err := w.request("product", http.MethodGet, "/api/v1/branding", "", false); err != nil {
		return err
	}
	b, err := w.brand()
	if err != nil {
		return err
	}
	logo, ok := b.Logos["full"]
	if !ok {
		return fmt.Errorf("no full logo: %s", w.body)
	}
	return w.request("product", http.MethodGet, logo.URL, "", false)
}

// saveBrand saves brand against the current version, or against the one
// before the last change when stale.
func (w *featureWorld) saveBrand(brand string, stale bool) error {
	version := w.lastVersion
	if !stale {
		if err := w.request("operator", http.MethodGet, "/operator/v1/branding", "", false); err != nil {
			return err
		}
		b, err := w.brand()
		if err != nil {
			return err
		}
		version, w.lastVersion = b.Version, b.Version
	}
	body := fmt.Sprintf(`{"basedOn":%q,"brand":%s}`, version, brand)
	return w.request("operator", http.MethodPut, "/operator/v1/branding", body, true)
}
