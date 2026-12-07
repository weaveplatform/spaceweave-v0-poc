package acceptance

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/identity/adapters/oidc/oidctest"
)

// ssoCookie is the single sign-on attempt cookie a reply set, as a Cookie
// header value.
func (r reply) ssoCookie() string {
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if strings.HasSuffix(c.Name, "spaceweave_sso") && c.Value != "" {
			return c.Name + "=" + c.Value
		}
	}
	return ""
}

// signInThrough runs a browser's single sign-on at the built server, as
// whoever iss was last told, and returns the callback's reply.
func signInThrough(t *testing.T, base string, iss *oidctest.Issuer, provider, next string) reply {
	t.Helper()
	start := send(t, base, call{method: "GET", path: "/auth/sign-in/" + provider + "?next=" + url.QueryEscape(next)})
	if start.status != http.StatusSeeOther || start.ssoCookie() == "" {
		t.Fatalf("start: %s %v", start, start.header)
	}
	back, err := iss.SignIn(start.header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(back.String(), base+"/auth/oidc/callback?") {
		t.Fatalf("the provider sent the browser to %s", back)
	}
	return send(t, base, call{method: "GET", path: back.RequestURI(), cookie: start.ssoCookie()})
}

func TestAccSingleSignOnWithOIDC(t *testing.T) {
	v := serve(t, newAutoSite(t))
	iss, err := oidctest.New("spaceweave", "acceptance-secret")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(iss.Close)

	r := send(t, v.base, call{method: "POST", path: "/operator/v1/identity-providers", token: v.token, body: fmt.Sprintf(
		`{"name":"Entra","issuer":%q,"clientId":"spaceweave","clientSecret":"acceptance-secret","enabled":true,`+
			`"createUsers":true,"defaultRoles":["viewer"],"groupRoles":[{"group":"g-editors","role":"editor"}]}`, iss.URL)})
	if r.status != http.StatusCreated {
		t.Fatalf("add provider: %s", r)
	}
	if r = send(t, v.base, call{method: "POST", path: "/operator/v1/identity-providers/entra/check", token: v.token}); r.status != 200 ||
		!strings.Contains(string(r.body), `"ok":true`) {
		t.Fatalf("check: %s", r)
	}
	if r = send(t, v.base, call{method: "GET", path: "/api/v1/sign-in-options"}); r.status != 200 ||
		!strings.Contains(string(r.body), `"startUrl":"/auth/sign-in/entra"`) {
		t.Fatalf("options: %s", r)
	}

	// A new person in the editors group signs in, gets an account, and
	// may edit.
	iss.As(map[string]any{"sub": "pat-1", "email": "pat@example.test", "name": "Pat", "groups": []string{"g-editors"}})
	back := signInThrough(t, v.base, iss, "entra", "/admin.html")
	if back.status != http.StatusSeeOther || back.header.Get("Location") != "/admin.html" || back.cookie() == "" {
		t.Fatalf("callback: %s %v", back, back.header)
	}
	r = send(t, v.base, call{method: "GET", path: "/api/v1/me", cookie: back.cookie()})
	var me struct {
		Email        string
		Roles        []string
		Capabilities []string
	}
	if r.status != 200 || json.Unmarshal(r.body, &me) != nil || me.Email != "pat@example.test" ||
		!strings.Contains(strings.Join(me.Capabilities, " "), "plans.edit") {
		t.Fatalf("me: %s", r)
	}

	// A token signed by a key the provider doesn't publish is refused,
	// and the administrator can see why.
	iss.SignWithOtherKey(true)
	refused := signInThrough(t, v.base, iss, "entra", "/")
	if refused.status != http.StatusSeeOther || refused.header.Get("Location") != "/login.html?error=failed" || refused.cookie() != "" {
		t.Fatalf("forged: %s %v", refused, refused.header)
	}
	iss.SignWithOtherKey(false)
	if r = send(
		t,
		v.base,
		call{method: "GET", path: "/operator/v1/events?type=spaceweave.identity.sign_in.refused", token: v.token},
	); !strings.Contains(
		string(r.body),
		`"outcome":"refused"`,
	) {
		t.Fatalf("audit log: %s", r)
	}

	// Password sign-in off: the provider is the way in for everyone but
	// administrators.
	var settings struct{ Version int }
	r = send(t, v.base, call{method: "GET", path: "/operator/v1/access-settings", token: v.token})
	if json.Unmarshal(r.body, &settings) != nil {
		t.Fatalf("settings: %s", r)
	}
	r = send(t, v.base, call{
		method: "PUT", path: fmt.Sprintf("/operator/v1/access-settings?basedOn=%d", settings.Version), token: v.token,
		body: `{"anonymousViewing":false,"sessionIdleMinutes":480,"sessionMaxHours":168,"localSignIn":false}`,
	})
	if r.status != 200 {
		t.Fatalf("password sign-in off: %s", r)
	}
	if r = send(t, v.base, call{method: "GET", path: "/api/v1/sign-in-options"}); !strings.Contains(string(r.body), `"localSignIn":false`) {
		t.Fatalf("options: %s", r)
	}
	r = send(t, v.base, call{
		method: "POST", path: "/api/v1/session", guard: true,
		body: `{"email":"admin@example.test","password":"` + adminPassword + `"}`,
	})
	if r.status != 200 {
		t.Fatalf("an administrator's password: %s", r)
	}
}
