package core_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/core"
)

func TestUnitNewVerifierIsLongEnoughForPKCE(t *testing.T) {
	v, err := core.NewVerifier(bytes.NewReader(make([]byte, 32)))
	if err != nil || len(v) != 43 || strings.ContainsAny(v, "+/=") {
		t.Fatalf("%q %v", v, err)
	}
	if _, err := core.NewVerifier(iotest.ErrReader(errors.New("no entropy"))); err == nil {
		t.Fatal("a failing random source must fail")
	}
}

func TestUnitNormaliseProviderFillsDefaultsAndTidies(t *testing.T) {
	in := core.NormaliseProvider(api.ProviderInput{
		Name: "  Entra ", Issuer: " https://login.example.com/tenant/v2.0/ ", ClientID: " abc ",
		Domains: []string{"Example.COM", " @example.com", "", "other.org"}, DefaultRoles: []string{"viewer", " viewer"},
		GroupRoles: []api.GroupRole{{Group: " g1 ", Role: "editor"}, {Group: "g1", Role: "editor"}},
	})
	if in.Name != "Entra" || in.Issuer != "https://login.example.com/tenant/v2.0" || in.ClientID != "abc" {
		t.Fatalf("%+v", in)
	}
	if !slices.Equal(in.Scopes, core.DefaultScopes) || in.Claims != core.DefaultClaims {
		t.Fatalf("defaults: %v %+v", in.Scopes, in.Claims)
	}
	if !slices.Equal(in.Domains, []string{"example.com", "other.org"}) || !slices.Equal(in.DefaultRoles, []string{"viewer"}) ||
		len(in.GroupRoles) != 1 {
		t.Fatalf("tidied: %v %v %v", in.Domains, in.DefaultRoles, in.GroupRoles)
	}
	// Scopes named without openid still ask for it.
	if got := core.NormaliseProvider(api.ProviderInput{Scopes: []string{"email", "email"}}).Scopes; !slices.Equal(got, []string{"openid", "email"}) {
		t.Fatalf("scopes %v", got)
	}
}

func TestUnitCheckProvider(t *testing.T) {
	roles := core.BuiltInRoles()
	good := core.NormaliseProvider(api.ProviderInput{
		Name: "Entra", Issuer: "https://login.example.com/t/v2.0", ClientID: "client",
		GroupRoles: []api.GroupRole{{Group: "g", Role: "editor"}},
	})
	if p := core.CheckProvider(good, roles, nil); len(p) != 0 {
		t.Fatal(p)
	}
	secret := strings.Repeat("s", core.MaxClientSecret+1)
	for name, tc := range map[string]struct {
		edit func(*api.ProviderInput)
		want string
	}{
		"no name":          {func(p *api.ProviderInput) { p.Name = "" }, "name is required"},
		"taken name":       {func(p *api.ProviderInput) { p.Name = "entra" }, "already called"},
		"no client":        {func(p *api.ProviderInput) { p.ClientID = "" }, "client ID is required"},
		"spaced client":    {func(p *api.ProviderInput) { p.ClientID = "a b" }, "one word"},
		"long secret":      {func(p *api.ProviderInput) { p.ClientSecret = &secret }, "client secret"},
		"many scopes":      {func(p *api.ProviderInput) { p.Scopes = make([]string, core.MaxScopes+1) }, "scopes"},
		"spaced scope":     {func(p *api.ProviderInput) { p.Scopes = []string{`a"b`} }, "one word"},
		"spaced claim":     {func(p *api.ProviderInput) { p.Claims.Groups = "a b" }, "groups claim"},
		"many domains":     {func(p *api.ProviderInput) { p.Domains = make([]string, core.MaxDomains+1) }, "domains"},
		"bad domain":       {func(p *api.ProviderInput) { p.Domains = []string{"nodot"} }, "not an email domain"},
		"unknown role":     {func(p *api.ProviderInput) { p.DefaultRoles = []string{"boss"} }, `role "boss" does not exist`},
		"many mappings":    {func(p *api.ProviderInput) { p.GroupRoles = make([]api.GroupRole, core.MaxGroupRoles+1) }, "group mappings"},
		"unnamed group":    {func(p *api.ProviderInput) { p.GroupRoles = []api.GroupRole{{Role: "editor"}} }, "must be named"},
		"unknown map role": {func(p *api.ProviderInput) { p.GroupRoles = []api.GroupRole{{Group: "g", Role: "boss"}} }, "does not exist"},
		"plain http":       {func(p *api.ProviderInput) { p.Issuer = "http://login.example.com" }, "https://"},
	} {
		t.Run(name, func(t *testing.T) {
			in := good
			tc.edit(&in)
			p := core.CheckProvider(in, roles, []api.Provider{{Name: "Entra"}})
			if !strings.Contains(strings.Join(p, "; "), tc.want) {
				t.Fatalf("%v, want %q", p, tc.want)
			}
		})
	}
}

func TestUnitCheckIssuer(t *testing.T) {
	for issuer, ok := range map[string]bool{
		"https://login.microsoftonline.com/t/v2.0": true,
		"http://127.0.0.1:8080":                    true,
		"http://localhost:5556/dex":                true,
		"http://[::1]:9000":                        true,
		"":                                         false,
		"http://idp.example.com":                   false,
		"ftp://idp.example.com":                    false,
		"https://idp.example.com?x=1":              false,
		"https://idp.example.com#x":                false,
		"https://user@idp.example.com":             false,
		"not a url":                                false,
		"https://" + strings.Repeat("a", 300):      false,
	} {
		if got := len(core.CheckIssuer(issuer)) == 0; got != ok {
			t.Errorf("%q: ok %v, want %v", issuer, got, ok)
		}
	}
}

func TestUnitReadClaims(t *testing.T) {
	p := api.Provider{Claims: core.DefaultClaims}
	who, reason := core.ReadClaims(map[string]any{
		"sub": "s1", "email": "Pat@Example.com", "name": " Pat \n Person ", "groups": []any{"g1", 2, "", "g2"},
	}, p)
	if reason != "" || who.Subject != "s1" || who.Email != "pat@example.com" || who.Name != "Pat Person" ||
		!slices.Equal(who.Groups, []string{"g1", "g2"}) || who.Overage {
		t.Fatalf("%+v %q", who, reason)
	}
	// Entra: no email claim, but preferred_username is the address; one
	// group as a string; too many groups left out.
	who, reason = core.ReadClaims(map[string]any{
		"sub": "s2", "preferred_username": "kim@example.com", "groups": "g3",
		"_claim_names": map[string]any{"groups": "src1"},
	}, p)
	if reason != "" || who.Email != "kim@example.com" || who.Name != "kim" || !slices.Equal(who.Groups, []string{"g3"}) || !who.Overage {
		t.Fatalf("%+v %q", who, reason)
	}
	long := strings.Repeat("é", core.MaxName+10)
	if who, _ := core.ReadClaims(map[string]any{"sub": "s", "email": "a@b.co", "name": long}, p); len([]rune(who.Name)) != core.MaxName {
		t.Fatalf("name not cut: %d", len([]rune(who.Name)))
	}
	custom := api.Provider{Claims: api.Claims{Email: "mail", Name: "display", Groups: "roles"}}
	if who, _ := core.ReadClaims(map[string]any{"sub": "s", "mail": "a@b.co", "display": "A", "roles": []any{"r"}}, custom); who.Email != "a@b.co" ||
		who.Name != "A" || who.Groups[0] != "r" {
		t.Fatalf("custom claims %+v", who)
	}
	for name, tc := range map[string]struct {
		claims  map[string]any
		domains []string
		want    string
	}{
		"no subject":     {map[string]any{"email": "a@b.co"}, nil, api.SSOFailed},
		"no email":       {map[string]any{"sub": "s"}, nil, api.SSONoEmail},
		"not an address": {map[string]any{"sub": "s", "email": "nobody"}, nil, api.SSONoEmail},
		"unverified":     {map[string]any{"sub": "s", "email": "a@b.co", "email_verified": false}, nil, api.SSONoEmail},
		"other domain":   {map[string]any{"sub": "s", "email": "a@b.co"}, []string{"example.com"}, api.SSODomain},
	} {
		t.Run(name, func(t *testing.T) {
			if _, reason := core.ReadClaims(tc.claims, api.Provider{Domains: tc.domains}); reason != tc.want {
				t.Fatalf("%q, want %q", reason, tc.want)
			}
		})
	}
}

func TestUnitRolesFor(t *testing.T) {
	p := api.Provider{DefaultRoles: []string{"viewer"}, GroupRoles: []api.GroupRole{
		{Group: "eds", Role: "editor"}, {Group: "admins", Role: "administrator"}, {Group: "also-eds", Role: "editor"},
	}}
	if got := core.RolesFor(p, []string{"eds", "also-eds", "other"}); !slices.Equal(got, []string{"viewer", "editor"}) {
		t.Fatal(got)
	}
	if got := core.RolesFor(api.Provider{}, nil); got == nil || len(got) != 0 {
		t.Fatalf("%#v", got)
	}
}

func TestUnitSafeNext(t *testing.T) {
	for next, want := range map[string]string{
		"/admin.html#roles":             "/admin.html#roles",
		"":                              "/",
		"https://evil.test":             "/",
		"//evil.test":                   "/",
		`/\evil.test`:                   "/",
		"/a b":                          "/",
		"/" + strings.Repeat("a", 2001): "/",
	} {
		if got := core.SafeNext(next); got != want {
			t.Errorf("%q: %q, want %q", next, got, want)
		}
	}
}
