package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/identity/adapters/oidc/oidctest"
)

// cookieNamed is the value the reply set for the cookie name, and whether
// it set one at all; a cleared cookie has an empty value.
func cookieNamed(w *httptest.ResponseRecorder, name string) (string, bool) {
	for _, c := range w.Result().Cookies() {
		if c.Name == name {
			return c.Value, true
		}
	}
	return "", false
}

func TestUnitSingleSignOnThroughTheRouter(t *testing.T) {
	r := newRig(t)
	_, admin := r.claim()
	iss, err := oidctest.New("spaceweave", "client-secret")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(iss.Close)

	var provider struct {
		ID        string
		Version   int
		SecretSet bool
	}
	r.expect(exchange{method: "POST", path: "/operator/v1/identity-providers", token: admin, body: fmt.Sprintf(
		`{"name":"Entra","issuer":%q,"clientId":"spaceweave","clientSecret":"client-secret","enabled":true,`+
			`"createUsers":true,"defaultRoles":["viewer"],"groupRoles":[{"group":"g-eds","role":"editor"}]}`, iss.URL)},
		201, &provider)
	if provider.ID != "entra" || !provider.SecretSet {
		t.Fatalf("provider %+v", provider)
	}
	var check struct{ OK bool }
	r.expect(exchange{method: "POST", path: "/operator/v1/identity-providers/entra/check", token: admin}, 200, &check)
	if !check.OK {
		t.Fatal("check failed")
	}
	var list struct{ Providers []map[string]any }
	r.expect(exchange{method: "GET", path: "/operator/v1/identity-providers", token: admin}, 200, &list)
	r.expect(exchange{method: "GET", path: "/operator/v1/identity-providers/entra", token: admin}, 200, nil)
	if len(list.Providers) != 1 || list.Providers[0]["clientSecret"] != nil {
		t.Fatalf("list %+v", list)
	}

	// The sign-in page learns of the provider without signing in.
	var opts struct {
		LocalSignIn bool
		Providers   []struct{ ID, Name, StartURL string }
	}
	r.expect(exchange{method: "GET", path: "/api/v1/sign-in-options"}, 200, &opts)
	if !opts.LocalSignIn || len(opts.Providers) != 1 || opts.Providers[0].StartURL != "/auth/sign-in/entra" {
		t.Fatalf("options %+v", opts)
	}

	// Start: a cookie for the attempt, and off to the provider.
	iss.As(map[string]any{"sub": "s1", "email": "pat@example.com", "name": "Pat", "groups": []string{"g-eds"}})
	w := r.expect(exchange{method: "GET", path: "/auth/sign-in/entra?next=%2Fadmin.html"}, http.StatusSeeOther, nil)
	attempt, ok := cookieNamed(w, "spaceweave_sso")
	if !ok || !strings.HasPrefix(attempt, "swo_") || !strings.HasPrefix(w.Header().Get("Location"), iss.URL+"/authorize?") ||
		w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("start %v", w.Header())
	}
	to, err := iss.SignIn(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if to.String() != "http://localhost/auth/oidc/callback?"+to.RawQuery {
		t.Fatalf("redirect URI %s", to)
	}

	// Back: signed in, the attempt cookie cleared, on to next.
	w = r.expect(exchange{method: "GET", path: to.RequestURI(), cookie: "spaceweave_sso=" + attempt}, http.StatusSeeOther, nil)
	if cleared, ok := cookieNamed(w, "spaceweave_sso"); !ok || cleared != "" || w.Header().Get("Location") != "/admin.html" {
		t.Fatalf("callback %v", w.Header())
	}
	session := cookieOf(t, w)
	var me struct {
		Email        string
		Capabilities []string
	}
	r.expect(exchange{method: "GET", path: "/api/v1/me", cookie: session}, 200, &me)
	if me.Email != "pat@example.com" || !strings.Contains(strings.Join(me.Capabilities, " "), "plans.edit") {
		t.Fatalf("me %+v", me)
	}

	// The same callback again, or without the cookie, goes back to the
	// sign-in page saying why.
	for _, cookie := range []string{"spaceweave_sso=" + attempt, ""} {
		w = r.expect(exchange{method: "GET", path: to.RequestURI(), cookie: cookie}, http.StatusSeeOther, nil)
		if w.Header().Get("Location") != "/login.html?error=expired" {
			t.Fatalf("replay %v", w.Header())
		}
	}
	w = r.expect(exchange{method: "GET", path: "/auth/sign-in/nope?next=%2Fadmin.html"}, http.StatusSeeOther, nil)
	if loc, _ := url.Parse(w.Header().Get("Location")); loc.Path != "/login.html" || loc.Query().Get("error") != "unavailable" ||
		loc.Query().Get("next") != "/admin.html" {
		t.Fatalf("unknown provider %v", w.Header())
	}

	// Password sign-in off: left out of a settings change it stays as it
	// is; a person who isn't an administrator is told to use the provider.
	var settings struct {
		LocalSignIn bool
		Version     int
	}
	r.expect(exchange{method: "GET", path: "/operator/v1/access-settings", token: admin}, 200, &settings)
	r.expect(exchange{
		method: "PUT", path: fmt.Sprintf("/operator/v1/access-settings?basedOn=%d", settings.Version), token: admin,
		body: `{"anonymousViewing":false,"sessionIdleMinutes":480,"sessionMaxHours":168,"localSignIn":false}`,
	}, 200, &settings)
	r.expect(exchange{
		method: "PUT", path: fmt.Sprintf("/operator/v1/access-settings?basedOn=%d", settings.Version), token: admin,
		body: `{"anonymousViewing":true,"sessionIdleMinutes":480,"sessionMaxHours":168}`,
	}, 200, &settings)
	if settings.LocalSignIn {
		t.Fatal("password sign-in turned back on by a change that didn't name it")
	}
	var invited struct{ Invitation struct{ Code string } }
	r.expect(exchange{
		method: "POST", path: "/operator/v1/users", token: admin,
		body: `{"email":"kim@example.test","name":"Kim","roles":["viewer"]}`,
	}, 201, &invited)
	w = r.expect(exchange{
		method: "POST", path: "/api/v1/invitations/accept",
		body: fmt.Sprintf(`{"code":%q,"password":"a long enough password"}`, invited.Invitation.Code),
	}, 403, nil)
	if !strings.Contains(w.Body.String(), "single sign-on") {
		t.Fatalf("refusal %s", w.Body)
	}

	// The only way in can't be deleted; once passwords are back, it can.
	r.expect(exchange{
		method: "DELETE", path: fmt.Sprintf("/operator/v1/identity-providers/entra?basedOn=%d", provider.Version),
		token: admin,
	}, 409, nil)
	r.expect(exchange{
		method: "PUT", path: fmt.Sprintf("/operator/v1/access-settings?basedOn=%d", settings.Version), token: admin,
		body: `{"anonymousViewing":false,"sessionIdleMinutes":480,"sessionMaxHours":168,"localSignIn":true}`,
	}, 200, nil)
	r.expect(exchange{method: "PUT", path: "/operator/v1/identity-providers/entra?basedOn=1", token: admin, body: fmt.Sprintf(
		`{"name":"Microsoft","issuer":%q,"clientId":"spaceweave","enabled":false}`, iss.URL)}, 200, &provider)
	r.expect(exchange{
		method: "DELETE", path: fmt.Sprintf("/operator/v1/identity-providers/entra?basedOn=%d", provider.Version),
		token: admin,
	}, 204, nil)
	r.expect(exchange{method: "GET", path: "/operator/v1/identity-providers/entra", token: admin}, 404, nil)
}
