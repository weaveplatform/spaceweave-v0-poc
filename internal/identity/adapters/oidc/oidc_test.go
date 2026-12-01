package oidc_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/oidc"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/oidc/oidctest"
)

const redirect = "http://127.0.0.1:1/auth/oidc/callback"

func provider(t *testing.T) (*oidctest.Issuer, identity.OIDCClient) {
	t.Helper()
	iss, err := oidctest.New("client-1", "secret-1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(iss.Close)
	return iss, identity.OIDCClient{
		Issuer: iss.URL, ClientID: "client-1", ClientSecret: "secret-1", RedirectURI: redirect,
		Scopes: []string{"openid", "email"},
	}
}

// signIn runs a sign-in to the provider's answer and returns the code.
func signIn(t *testing.T, rp *oidc.RelyingParty, iss *oidctest.Issuer, c identity.OIDCClient, nonce string) string {
	t.Helper()
	to, err := rp.AuthURL(t.Context(), c, "state-1", nonce, strings.Repeat("v", 43))
	if err != nil {
		t.Fatal(err)
	}
	back, err := iss.SignIn(to)
	if err != nil {
		t.Fatal(err)
	}
	if back.Query().Get("state") != "state-1" || back.Query().Get("code") == "" {
		t.Fatalf("back %s", back)
	}
	return back.Query().Get("code")
}

func TestUnitSignInReturnsTheVerifiedClaims(t *testing.T) {
	iss, c := provider(t)
	iss.As(map[string]any{"sub": "s1", "email": "pat@example.com", "groups": []string{"g1"}})
	rp := oidc.New(oidc.Options{})
	to, err := rp.AuthURL(t.Context(), c, "state-1", "nonce-1", strings.Repeat("v", 43))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(to)
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("nonce") != "nonce-1" || q.Get("client_id") != "client-1" ||
		q.Get("redirect_uri") != redirect || q.Get("scope") != "openid email" {
		t.Fatalf("authorization request %s", to)
	}
	code := signIn(t, rp, iss, c, "nonce-1")
	claims, err := rp.Exchange(t.Context(), c, code, strings.Repeat("v", 43), "nonce-1")
	if err != nil || claims["sub"] != "s1" || claims["email"] != "pat@example.com" {
		t.Fatalf("%v %v", claims, err)
	}
	// A code is redeemed once.
	if _, err := rp.Exchange(t.Context(), c, code, strings.Repeat("v", 43), "nonce-1"); !errors.Is(err, oidc.ErrProvider) {
		t.Fatalf("second redemption: %v", err)
	}
}

func TestUnitAnIDTokenThatDoesNotCheckOutIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		tamper   func(map[string]any)
		otherKey bool
		nonce    string
		verifier string
		secret   string
		want     error
	}{
		"another audience":  {tamper: func(c map[string]any) { c["aud"] = "someone-else" }, want: oidc.ErrToken},
		"another issuer":    {tamper: func(c map[string]any) { c["iss"] = "https://evil.test" }, want: oidc.ErrToken},
		"expired":           {tamper: func(c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() }, want: oidc.ErrToken},
		"another nonce":     {nonce: "someone-elses", want: oidc.ErrToken},
		"forged signature":  {otherKey: true, want: oidc.ErrToken},
		"wrong verifier":    {verifier: strings.Repeat("w", 43), want: oidc.ErrProvider},
		"wrong secret":      {secret: "guess", want: oidc.ErrProvider},
		"no nonce returned": {tamper: func(c map[string]any) { delete(c, "nonce") }, want: oidc.ErrToken},
	} {
		t.Run(name, func(t *testing.T) {
			iss, c := provider(t)
			iss.Tamper(tc.tamper)
			iss.SignWithOtherKey(tc.otherKey)
			rp := oidc.New(oidc.Options{})
			code := signIn(t, rp, iss, c, "nonce-1")
			nonce, verifier := "nonce-1", strings.Repeat("v", 43)
			if tc.nonce != "" {
				nonce = tc.nonce
			}
			if tc.verifier != "" {
				verifier = tc.verifier
			}
			if tc.secret != "" {
				c.ClientSecret = tc.secret
			}
			if _, err := rp.Exchange(t.Context(), c, code, verifier, nonce); !errors.Is(err, tc.want) {
				t.Fatalf("%v, want %v", err, tc.want)
			}
		})
	}
}

func TestUnitTheProviderMustAnswerAnIDToken(t *testing.T) {
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_, _ = w.Write([]byte(`{"issuer":"` + base + `","authorization_endpoint":"` + base + `/a","token_endpoint":"` +
				base + `/t","jwks_uri":"` + base + `/k"}`))
		case "/t":
			_, _ = w.Write([]byte(`{"access_token":"x","token_type":"Bearer"}`))
		}
	}))
	t.Cleanup(srv.Close)
	base = srv.URL
	rp := oidc.New(oidc.Options{})
	_, err := rp.Exchange(t.Context(), identity.OIDCClient{Issuer: base, ClientID: "c"}, "code", "v", "n")
	if !errors.Is(err, oidc.ErrProvider) || !strings.Contains(err.Error(), "no id_token") {
		t.Fatal(err)
	}
}

func TestUnitDiscoveryIsChecked(t *testing.T) {
	doc := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(doc))
		case "/away/.well-known/openid-configuration":
			http.Redirect(w, r, "http://idp.example.com/.well-known/openid-configuration", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	base := srv.URL
	rp := oidc.New(oidc.Options{Client: &http.Client{Timeout: time.Second}})
	for name, tc := range map[string]struct {
		issuer, doc, want string
	}{
		"another issuer":            {base, `{"issuer":"https://evil.test","authorization_endpoint":"https://a","token_endpoint":"https://t","jwks_uri":"https://k"}`, "did not match"},
		"plain http token endpoint": {base, `{"issuer":"` + base + `","authorization_endpoint":"https://a.test/a","token_endpoint":"http://t.example.com/t","jwks_uri":"https://k.test/k"}`, "token_endpoint"},
		"not json":                  {base, `nope`, "discovery"},
		"plain http issuer":         {"http://idp.example.com", "", "https://"},
		"redirected off site":       {base + "/away", "", "redirected"},
	} {
		t.Run(name, func(t *testing.T) {
			doc = tc.doc
			err := rp.Discover(t.Context(), tc.issuer)
			if !errors.Is(err, oidc.ErrProvider) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v, want %q", err, tc.want)
			}
		})
	}
	// A bad issuer fails the sign-in before it starts.
	if _, err := rp.AuthURL(t.Context(), identity.OIDCClient{Issuer: "http://idp.example.com"}, "s", "n", "v"); err == nil {
		t.Fatal("started a sign-in at an unchecked issuer")
	}
	if _, err := rp.Exchange(t.Context(), identity.OIDCClient{Issuer: "http://idp.example.com"}, "c", "v", "n"); err == nil {
		t.Fatal("redeemed a code at an unchecked issuer")
	}
}

func TestUnitDiscoveryIsCachedForAnHour(t *testing.T) {
	iss, c := provider(t)
	now := time.Now()
	rp := oidc.New(oidc.Options{Now: func() time.Time { return now }})
	if err := rp.Discover(t.Context(), iss.URL); err != nil {
		t.Fatal(err)
	}
	iss.Close()
	// Cached: starting needs no request.
	if _, err := rp.AuthURL(t.Context(), c, "s", "n", strings.Repeat("v", 43)); err != nil {
		t.Fatal(err)
	}
	now = now.Add(oidc.CacheFor)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if _, err := rp.AuthURL(ctx, c, "s", "n", strings.Repeat("v", 43)); err == nil {
		t.Fatal("an hour later the document must be read again")
	}
}
