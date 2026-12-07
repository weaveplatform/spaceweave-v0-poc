package acceptance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/cucumber/godog"
)

func identitySteps(sc *godog.ScenarioContext, world func() *featureWorld) {
	sc.Step(`^a running SpaceWeave server nobody has set up$`, func() {
		w := world()
		w.started(serveUnclaimed(w.t, newAutoSite(w.t)))
	})
	sc.Step(`^someone sets it up with the code "([^"]*)"$`, func(code string) error {
		return world().setUp(code)
	})
	sc.Step(`^someone sets it up with the setup code$`, func() error { return world().setUp(setupCode) })
	sc.Step(`^the response signs the browser in$`, func() error {
		w := world()
		c := w.header.Get("Set-Cookie")
		if !strings.HasPrefix(c, "spaceweave_session=sws_") || !strings.Contains(c, "HttpOnly") ||
			!strings.Contains(c, "SameSite=Lax") {
			return fmt.Errorf("session cookie: %q", c)
		}
		return nil
	})
	sc.Step(`^the response sends the browser to sign in$`, func() error {
		w := world()
		if w.status != http.StatusSeeOther || !strings.HasPrefix(w.header.Get("Location"), "/login.html?next=") {
			return fmt.Errorf("HTTP %d to %q", w.status, w.header.Get("Location"))
		}
		return nil
	})
	sc.Step(`^a browser that isn't signed in opens "([^"]+)"$`, func(path string) error {
		return world().navigate(path)
	})
	sc.Step(`^an? "([^"]+)" client sends guarded JSON '([^']*)' to "([^"]+)"$`, func(who, body, path string) error {
		return world().request(who, http.MethodPost, path, body, true)
	})
	sc.Step(`^an? "([^"]+)" session sends "([^"]+)" to "([^"]+)" without the X-Spaceweave header$`,
		func(role, method, path string) error {
			return world().request(role+" session", method, path, "{}", false)
		})
	sc.Step(`^an? "([^"]+)" has revoked a token of theirs$`, func(role string) error { return world().revoke(role) })
	sc.Step(`^the administrator disables the "([^"]+)"$`, func(role string) error { return world().disable(role) })
	sc.Step(`^the administrator turns anonymous viewing (on|off)$`, func(state string) error {
		return world().anonymousViewing(state == "on")
	})
	sc.Step(`^the administrator's password is given wrongly (\d+) times$`, func(n int) error {
		w := world()
		for range n {
			if err := w.signIn("admin@example.test", "not the password"); err != nil {
				return err
			}
		}
		return nil
	})
	sc.Step(`^the administrator signs in with the right password$`, func() error {
		return world().signIn("admin@example.test", adminPassword)
	})
	sc.Step(`^the server is started with "([^"]+)" set$`, func(name string) {
		world().startRefused(name)
	})
	sc.Step(`^it refuses to start, naming "([^"]+)"$`, func(name string) error {
		w := world()
		if !strings.Contains(w.refused, name) || !strings.Contains(w.refused, "no longer does anything") {
			return fmt.Errorf("serve: %s", w.refused)
		}
		return nil
	})
}

func (w *featureWorld) setUp(code string) error {
	body := fmt.Sprintf(`{"code":%q,"name":"Ada Admin","email":"admin@example.test","password":%q}`, code, adminPassword)
	return w.request("anonymous", http.MethodPost, "/api/v1/setup", body, true)
}

func (w *featureWorld) signIn(email, password string) error {
	body := fmt.Sprintf(`{"email":%q,"password":%q}`, email, password)
	return w.request("anonymous", http.MethodPost, "/api/v1/session", body, true)
}

// navigate is a browser's navigation: it asks for HTML.
func (w *featureWorld) navigate(path string) error {
	r := send(w.t, w.server.base, call{method: http.MethodGet, path: path, accept: "text/html"})
	w.status, w.header, w.body = r.status, r.header, r.body
	return nil
}

// revoke makes a personal token for role and revokes it with their
// session, keeping it in w.revoked.
func (w *featureWorld) revoke(role string) error {
	r := send(w.t, w.server.base, call{
		method: "POST", path: "/api/v1/me/tokens", cookie: w.session(role), guard: true,
		body: `{"name":"short-lived"}`,
	})
	var issued struct {
		Secret string
		Token  struct{ ID string }
	}
	if err := json.Unmarshal(r.body, &issued); err != nil || r.status != http.StatusCreated {
		return fmt.Errorf("token: %s", r)
	}
	r = send(w.t, w.server.base, call{
		method: "DELETE", path: "/api/v1/me/tokens/" + issued.Token.ID,
		cookie: w.session(role), guard: true,
	})
	if r.status != http.StatusNoContent {
		return fmt.Errorf("revoke: %s", r)
	}
	w.revoked = issued.Secret
	return nil
}

func (w *featureWorld) disable(role string) error {
	w.session(role)
	admin := w.tokens["administrator"]
	r := send(w.t, w.server.base, call{method: "GET", path: "/operator/v1/users?q=" + url.QueryEscape(role+"@example.test"), token: admin})
	var page struct {
		Users []struct {
			ID      string
			Version int
		}
	}
	if err := json.Unmarshal(r.body, &page); err != nil || len(page.Users) != 1 {
		return fmt.Errorf("find %s: %s", role, r)
	}
	u := page.Users[0]
	r = send(w.t, w.server.base, call{
		method: "PATCH", token: admin, body: `{"status":"disabled"}`,
		path: fmt.Sprintf("/operator/v1/users/%s?basedOn=%d", u.ID, u.Version),
	})
	if r.status != http.StatusOK {
		return fmt.Errorf("disable: %s", r)
	}
	return nil
}

func (w *featureWorld) anonymousViewing(on bool) error {
	admin := w.tokens["administrator"]
	r := send(w.t, w.server.base, call{method: "GET", path: "/operator/v1/access-settings", token: admin})
	var set struct {
		SessionIdleMinutes, SessionMaxHours, Version int
	}
	if err := json.Unmarshal(r.body, &set); err != nil {
		return fmt.Errorf("settings: %s", r)
	}
	body := fmt.Sprintf(`{"anonymousViewing":%t,"sessionIdleMinutes":%d,"sessionMaxHours":%d}`, on, set.SessionIdleMinutes, set.SessionMaxHours)
	r = send(w.t, w.server.base, call{
		method: "PUT", token: admin, body: body,
		path: fmt.Sprintf("/operator/v1/access-settings?basedOn=%d", set.Version),
	})
	if r.status != http.StatusOK {
		return fmt.Errorf("update settings: %s", r)
	}
	return nil
}

// startRefused runs serve with a retired variable set; it should stop at
// once, before listening.
func (w *featureWorld) startRefused(name string) {
	s := newAutoSite(w.t)
	s.env = append(s.env, name+"=anything")
	_, stderr, code := s.run("serve", "--addr", "127.0.0.1:0", "--site", filepath.Join(repoRoot, "web", "floorplan-iso"))
	w.refused = fmt.Sprintf("exit %d: %s", code, stderr)
	if code != 2 {
		w.refused = "did not refuse: " + w.refused
	}
}
