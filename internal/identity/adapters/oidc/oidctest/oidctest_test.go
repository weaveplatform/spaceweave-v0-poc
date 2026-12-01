package oidctest_test

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/identity/adapters/oidc/oidctest"
)

// The fake provider must refuse what a real one would, or a relying party
// that sends a broken request would pass its tests.
func TestUnitTheFakeProviderRefusesBadRequests(t *testing.T) {
	iss, err := oidctest.New("client", "secret")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(iss.Close)
	auth := func(change func(url.Values)) string {
		q := url.Values{
			"client_id": {"client"}, "redirect_uri": {"http://127.0.0.1/cb"}, "response_type": {"code"},
			"scope": {"openid email"}, "state": {"st"}, "code_challenge": {"ch"}, "code_challenge_method": {"S256"},
		}
		change(q)
		return iss.URL + "/authorize?" + q.Encode()
	}

	if _, err := iss.SignIn(auth(func(q url.Values) { q.Set("client_id", "other") })); !errors.Is(err, oidctest.ErrNoRedirect) {
		t.Fatalf("unknown client: %v", err)
	}
	for name, c := range map[string]struct {
		change func(url.Values)
		want   string
	}{
		"implicit flow": {func(q url.Values) { q.Set("response_type", "token") }, "invalid_request"},
		"no PKCE":       {func(q url.Values) { q.Del("code_challenge") }, "invalid_request"},
		"no openid":     {func(q url.Values) { q.Set("scope", "email") }, "invalid_scope"},
	} {
		back, err := iss.SignIn(auth(c.change))
		if err != nil || back.Query().Get("error") != c.want || back.Query().Get("state") != "st" {
			t.Errorf("%s: %v %v", name, back, err)
		}
	}

	// A code is redeemed only with the client's secret and the verifier.
	back, err := iss.SignIn(auth(func(url.Values) {}))
	if err != nil || back.Query().Get("code") == "" {
		t.Fatalf("sign in: %v %v", back, err)
	}
	for name, form := range map[string]url.Values{
		"wrong grant": {"grant_type": {"password"}, "code": {back.Query().Get("code")}, "redirect_uri": {"http://127.0.0.1/cb"}},
		"no code":     {"grant_type": {"authorization_code"}, "code": {"nope"}, "redirect_uri": {"http://127.0.0.1/cb"}},
	} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, iss.URL+"/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetBasicAuth("client", "secret")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: HTTP %d", name, res.StatusCode)
		}
	}
	iss.Close()
	if _, err := iss.SignIn(auth(func(url.Values) {})); err == nil {
		t.Fatal("a stopped provider answered")
	}
}
