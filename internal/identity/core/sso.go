package core

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
)

// Single sign-on limits. The admin page's form (js/admin/model.js) checks
// the same ones.
const (
	MaxProviderName = 60
	MaxIssuer       = 300
	MaxClientID     = 200
	MaxClientSecret = 1000
	MaxScopes       = 20
	MaxClaimName    = 100
	MaxDomains      = 50
	MaxGroupRoles   = 200
	MaxGroup        = 200
	// MaxDirectoryKey bounds a Google service account key; a real one is
	// about 2,400 bytes.
	MaxDirectoryKey = 10000
	// SSOFor is how long someone has to sign in at the provider: long
	// enough for a password and a second factor, short enough that a
	// stolen attempt cookie is soon useless.
	SSOFor = 10 * time.Minute
)

// PrefixSSO marks the secret of a sign-in attempt's cookie.
const PrefixSSO = "swo_"

// DefaultScopes are asked for when a provider names none: openid makes it
// OpenID Connect, and profile and email are where name and email are.
var DefaultScopes = []string{"openid", "profile", "email"}

// DefaultClaims are the claims read when a provider names none.
var DefaultClaims = api.Claims{Email: "email", Name: "name", Groups: "groups"}

// NewVerifier is a PKCE code verifier: 32 random bytes, which encode to
// 43 characters, the least RFC 7636 allows.
func NewVerifier(random io.Reader) (string, error) {
	b := make([]byte, 32)
	if _, err := io.ReadFull(random, b); err != nil {
		return "", fmt.Errorf("random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// NormaliseProvider fills a provider's defaults and tidies what people
// type: spaces, case in domains, a trailing slash on the issuer, repeats.
func NormaliseProvider(in api.ProviderInput) api.ProviderInput {
	if in.Vendor == "" {
		in.Vendor = api.VendorOIDC
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Issuer = strings.TrimSuffix(strings.TrimSpace(in.Issuer), "/")
	if in.Vendor == api.VendorGoogle && in.Issuer == "" {
		in.Issuer = api.GoogleIssuer
	}
	in.ClientID = strings.TrimSpace(in.ClientID)
	in.Scopes = tidy(in.Scopes, false)
	if len(in.Scopes) == 0 {
		in.Scopes = slices.Clone(DefaultScopes)
	} else if !slices.Contains(in.Scopes, "openid") {
		in.Scopes = append([]string{"openid"}, in.Scopes...)
	}
	in.Claims.Email = orDefault(in.Claims.Email, DefaultClaims.Email)
	in.Claims.Name = orDefault(in.Claims.Name, DefaultClaims.Name)
	in.Claims.Groups = orDefault(in.Claims.Groups, DefaultClaims.Groups)
	domains := make([]string, len(in.Domains))
	for i, d := range in.Domains {
		domains[i] = strings.TrimPrefix(strings.TrimSpace(d), "@")
	}
	in.Domains = tidy(domains, true)
	in.DefaultRoles = tidy(in.DefaultRoles, false)
	groups := make([]api.GroupRole, 0, len(in.GroupRoles))
	for _, g := range in.GroupRoles {
		g.Group, g.Role = strings.TrimSpace(g.Group), strings.TrimSpace(g.Role)
		if !slices.Contains(groups, g) {
			groups = append(groups, g)
		}
	}
	in.GroupRoles = groups
	if in.Vendor == api.VendorGoogle {
		// Google's groups are email addresses, in any case.
		for i := range in.GroupRoles {
			in.GroupRoles[i].Group = strings.ToLower(in.GroupRoles[i].Group)
		}
	}
	return in
}

func orDefault(s, def string) string {
	if s = strings.TrimSpace(s); s == "" {
		return def
	}
	return s
}

// tidy trims, drops empty and repeated entries and, with lower, folds case.
func tidy(in []string, lower bool) []string {
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if lower {
			s = strings.ToLower(s)
		}
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// CheckProvider lists what is wrong with a normalised provider. roles are
// every role, and others the other providers, whose names it must not take.
func CheckProvider(in api.ProviderInput, roles []api.Role, others []api.Provider) []string {
	p := checkName("name", in.Name, MaxProviderName)
	if !slices.Contains(api.Vendors, in.Vendor) {
		p = append(p, fmt.Sprintf("vendor %q is not one of entra, google, okta or oidc", in.Vendor))
	}
	p = append(p, checkGoogle(in)...)
	for _, o := range others {
		if strings.EqualFold(o.Name, in.Name) {
			p = append(p, fmt.Sprintf("a provider is already called %q", o.Name))
		}
	}
	p = append(p, CheckIssuer(in.Issuer)...)
	switch {
	case in.ClientID == "":
		p = append(p, "client ID is required")
	case len(in.ClientID) > MaxClientID, strings.ContainsFunc(in.ClientID, isSpaceOrControl):
		p = append(p, fmt.Sprintf("client ID must be one word of at most %d characters", MaxClientID))
	}
	// No secret is allowed: a public client proves itself with PKCE alone.
	if in.ClientSecret != nil && len(*in.ClientSecret) > MaxClientSecret {
		p = append(p, fmt.Sprintf("client secret must be at most %d characters", MaxClientSecret))
	}
	if len(in.Scopes) > MaxScopes {
		p = append(p, fmt.Sprintf("at most %d scopes", MaxScopes))
	}
	for _, s := range in.Scopes {
		if strings.ContainsFunc(s, isSpaceOrControl) || strings.ContainsAny(s, `"\`) {
			p = append(p, fmt.Sprintf("scope %q must be one word", s))
		}
	}
	for field, c := range map[string]string{"email": in.Claims.Email, "name": in.Claims.Name, "groups": in.Claims.Groups} {
		if utf8.RuneCountInString(c) > MaxClaimName || strings.ContainsFunc(c, isSpaceOrControl) {
			p = append(p, fmt.Sprintf("the %s claim must be one word of at most %d characters", field, MaxClaimName))
		}
	}
	if len(in.Domains) > MaxDomains {
		p = append(p, fmt.Sprintf("at most %d email domains", MaxDomains))
	}
	for _, d := range in.Domains {
		if !validEmail("a@" + d) {
			p = append(p, fmt.Sprintf("%q is not an email domain, such as example.com", d))
		}
	}
	p = append(p, CheckRoles(in.DefaultRoles, roles)...)
	if len(in.GroupRoles) > MaxGroupRoles {
		p = append(p, fmt.Sprintf("at most %d group mappings", MaxGroupRoles))
	}
	for _, g := range in.GroupRoles {
		switch {
		case g.Group == "" || len(g.Group) > MaxGroup:
			p = append(p, fmt.Sprintf("a mapped group must be named, in at most %d characters", MaxGroup))
		case !slices.ContainsFunc(roles, func(r api.Role) bool { return r.ID == g.Role }):
			p = append(p, fmt.Sprintf("group %q maps to role %q, which does not exist", g.Group, g.Role))
		}
	}
	return p
}

func isSpaceOrControl(r rune) bool { return r <= ' ' || r == 0x7f }

// checkGoogle holds Google to what makes it safe. Anyone can make a Google
// account with an address at any domain, and Google calls the address
// verified, so only the hd claim, the Workspace or Cloud Identity
// organisation's domain, says someone belongs to an organisation: a Google
// provider that makes accounts or matches them by email must name its
// domains, which are then checked against hd.
func checkGoogle(in api.ProviderInput) []string {
	if in.Vendor != api.VendorGoogle {
		var p []string
		if in.GoogleGroups {
			p = append(p, "only a Google provider can read groups from Google")
		}
		if in.DirectoryKey != nil && *in.DirectoryKey != "" {
			p = append(p, "only a Google provider takes a service account key")
		}
		return p
	}
	var p []string
	// A stand-in for Google on this machine is allowed, as plain HTTP is,
	// for development and tests.
	if u, err := url.Parse(in.Issuer); in.Issuer != api.GoogleIssuer && (err != nil || !Loopback(u.Hostname())) {
		p = append(p, "a Google provider's issuer is "+api.GoogleIssuer)
	}
	if len(in.Domains) == 0 && (in.CreateUsers || in.LinkByEmail) {
		p = append(p, "name your Google Workspace domains: otherwise anyone with a Google account could sign in")
	}
	if in.DirectoryKey != nil && *in.DirectoryKey != "" {
		p = append(p, CheckDirectoryKey(*in.DirectoryKey)...)
	}
	return p
}

// CheckDirectoryKey lists what is wrong with a Google service account key,
// as Google's console downloads it.
func CheckDirectoryKey(key string) []string {
	if len(key) > MaxDirectoryKey {
		return []string{fmt.Sprintf("the service account key must be at most %d characters", MaxDirectoryKey)}
	}
	var k struct {
		Type        string `json:"type"`
		ClientEmail string `json:"client_email"` //nolint:tagliatelle // Google's key file format
		PrivateKey  string `json:"private_key"`  //nolint:tagliatelle // Google's key file format
	}
	if json.Unmarshal([]byte(key), &k) != nil || k.Type != "service_account" || k.ClientEmail == "" ||
		!strings.Contains(k.PrivateKey, "PRIVATE KEY") {
		return []string{"the service account key must be the JSON file Google gives for a service account key"}
	}
	return nil
}

// CheckIssuer lists what is wrong with an issuer URL. It must be HTTPS,
// since the provider's keys and answers are trusted because of where they
// come from; plain HTTP is allowed only on this machine, for a provider
// run alongside for development or tests.
func CheckIssuer(issuer string) []string {
	u, err := url.Parse(issuer)
	switch {
	case issuer == "":
		return []string{"issuer URL is required"}
	case len(issuer) > MaxIssuer:
		return []string{fmt.Sprintf("issuer URL must be at most %d characters", MaxIssuer)}
	case err != nil || u.Host == "" || u.User != nil:
		return []string{"issuer must be a URL, such as https://login.microsoftonline.com/<tenant-id>/v2.0"}
	case u.RawQuery != "" || u.Fragment != "":
		return []string{"issuer URL must not have a query or fragment"}
	case u.Scheme == "https":
		return nil
	case u.Scheme == "http" && Loopback(u.Hostname()):
		return nil
	}
	return []string{"issuer URL must start with https://"}
}

// Loopback reports whether host is this machine.
func Loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Federated is who a provider says someone is.
type Federated struct {
	// Subject is the provider's id for them, which never changes or
	// passes to someone else, unlike an email address.
	Subject string
	Email   string
	Name    string
	Groups  []string
	// Overage is a groups claim the provider left out because there were
	// too many groups: Microsoft Entra ID does this beyond 200.
	Overage bool
	// Unknown, when set, says why the groups couldn't be read from where
	// they are kept, such as Google's directory.
	Unknown string
}

// ReadClaims is who an ID token's claims say someone is, or the reason
// they can't sign in.
func ReadClaims(claims map[string]any, p api.Provider) (Federated, string) {
	f := Federated{}
	f.Subject, _ = claims["sub"].(string)
	if f.Subject == "" {
		return f, api.SSOFailed
	}
	c := p.Claims
	email, _ := claims[orDefault(c.Email, DefaultClaims.Email)].(string)
	// Microsoft Entra ID often has no email claim for an account without
	// a mailbox; its preferred_username is then the sign-in address.
	if email == "" {
		email, _ = claims["preferred_username"].(string)
	}
	f.Email = Email(email)
	if !validEmail(f.Email) {
		return f, api.SSONoEmail
	}
	if verified, ok := claims["email_verified"].(bool); ok && !verified {
		return f, api.SSONoEmail
	}
	_, domain, _ := strings.Cut(f.Email, "@")
	if p.Vendor == api.VendorGoogle {
		// Google's own word for the organisation; see checkGoogle.
		domain, _ = claims["hd"].(string)
		domain = strings.ToLower(domain)
	}
	if len(p.Domains) > 0 && !slices.Contains(p.Domains, domain) {
		return f, api.SSODomain
	}
	name, _ := claims[orDefault(c.Name, DefaultClaims.Name)].(string)
	f.Name = strings.Join(strings.FieldsFunc(name, isSpaceOrControl), " ")
	if f.Name == "" {
		f.Name, _, _ = strings.Cut(f.Email, "@")
	}
	if utf8.RuneCountInString(f.Name) > MaxName {
		f.Name = string([]rune(f.Name)[:MaxName])
	}
	switch g := claims[orDefault(c.Groups, DefaultClaims.Groups)].(type) {
	case []any:
		for _, v := range g {
			if s, ok := v.(string); ok && s != "" {
				f.Groups = append(f.Groups, s)
			}
		}
	case string:
		f.Groups = []string{g}
	}
	if names, ok := claims["_claim_names"].(map[string]any); ok && names["groups"] != nil {
		f.Overage = true
	}
	return f, ""
}

// RolesFor are the roles a provider grants someone in groups: its default
// roles, then each mapped group's, without repeats.
func RolesFor(p api.Provider, groups []string) []string {
	out := slices.Clone(p.DefaultRoles)
	for _, g := range p.GroupRoles {
		if slices.Contains(groups, g.Group) && !slices.Contains(out, g.Role) {
			out = append(out, g.Role)
		}
	}
	if out == nil {
		out = []string{}
	}
	return out
}

// SafeNext is where to go after signing in: a path on this site, or the
// floor plans. An absolute or protocol-relative URL is refused, so a link
// can't use sign-in to send someone elsewhere.
func SafeNext(next string) string {
	if !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, `/\`) ||
		strings.ContainsFunc(next, isSpaceOrControl) || len(next) > 2000 {
		return "/"
	}
	return next
}
