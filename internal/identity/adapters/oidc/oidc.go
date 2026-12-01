// Package oidc reaches OpenID Connect providers for single sign-on: it
// reads each issuer's discovery document, sends the browser to its
// authorization endpoint with PKCE, redeems the code at its token
// endpoint and checks the ID token that comes back.
//
// An issuer, and every endpoint its discovery document names, must be
// HTTPS, or plain HTTP on this machine for a provider run alongside in
// development and tests: the provider's keys are trusted only because of
// where they come from. A discovery document is cached for an hour; the
// keys it names are fetched as go-oidc does, again whenever a token is
// signed by a key not yet seen.
package oidc

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/weaveplatform/spaceweave/internal/identity"
	"github.com/weaveplatform/spaceweave/internal/identity/core"
)

// CacheFor is how long a discovery document is kept.
const CacheFor = time.Hour

// Timeout bounds each request to a provider.
const Timeout = 10 * time.Second

// algorithms are the signatures accepted: asymmetric only, so a token
// can't be signed with a key anyone holding the client secret knows.
var algorithms = []string{
	gooidc.RS256, gooidc.RS384, gooidc.RS512, gooidc.PS256, gooidc.PS384, gooidc.PS512,
	gooidc.ES256, gooidc.ES384, gooidc.ES512, gooidc.EdDSA,
}

// Errors name the check that failed.
var (
	ErrProvider = errors.New("oidc: the provider")
	ErrToken    = errors.New("oidc: the ID token")
)

// Options configure a RelyingParty. Zero values take the defaults.
type Options struct {
	// Client makes the requests; its redirects are limited as the
	// issuer is. Defaults to one with Timeout.
	Client *http.Client
	Now    func() time.Time
}

// RelyingParty implements identity.OIDC.
type RelyingParty struct {
	client *http.Client
	now    func() time.Time

	mu    sync.Mutex
	known map[string]cached
}

type cached struct {
	p  *gooidc.Provider
	at time.Time
}

var _ identity.OIDC = (*RelyingParty)(nil)

// New is a RelyingParty.
func New(o Options) *RelyingParty {
	c := o.Client
	if c == nil {
		c = &http.Client{Timeout: Timeout}
	}
	limited := *c
	limited.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !trusted(req.URL) {
			return fmt.Errorf("%w redirected to %s", ErrProvider, req.URL.Redacted())
		}
		return nil
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	return &RelyingParty{client: &limited, now: now, known: map[string]cached{}}
}

func trusted(u *url.URL) bool {
	return u.Scheme == "https" && u.Host != "" || u.Scheme == "http" && core.Loopback(u.Hostname())
}

func (rp *RelyingParty) ctx(ctx context.Context) context.Context {
	return gooidc.ClientContext(ctx, rp.client)
}

// provider is issuer's discovery document, read again when older than
// CacheFor or when fresh.
func (rp *RelyingParty) provider(ctx context.Context, issuer string, fresh bool) (*gooidc.Provider, error) {
	now := rp.now()
	rp.mu.Lock()
	c, ok := rp.known[issuer]
	rp.mu.Unlock()
	if ok && !fresh && now.Sub(c.at) < CacheFor {
		return c.p, nil
	}
	if problems := core.CheckIssuer(issuer); len(problems) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrProvider, problems[0])
	}
	// go-oidc checks the document names this issuer exactly, and keeps
	// this party's client for fetching the keys later.
	p, err := gooidc.NewProvider(rp.ctx(ctx), issuer)
	if err != nil {
		return nil, fmt.Errorf("%w: discovery: %w", ErrProvider, err)
	}
	var doc struct {
		JWKS string `json:"jwks_uri"` //nolint:tagliatelle // OpenID Connect Discovery's name
	}
	if err := p.Claims(&doc); err != nil {
		return nil, fmt.Errorf("%w: discovery: %w", ErrProvider, err)
	}
	ep := p.Endpoint()
	for name, raw := range map[string]string{
		"authorization_endpoint": ep.AuthURL, "token_endpoint": ep.TokenURL, "jwks_uri": doc.JWKS,
	} {
		if u, err := url.Parse(raw); err != nil || !trusted(u) {
			return nil, fmt.Errorf("%w: discovery: %s %q is not an HTTPS URL", ErrProvider, name, raw)
		}
	}
	rp.mu.Lock()
	rp.known[issuer] = cached{p: p, at: now}
	rp.mu.Unlock()
	return p, nil
}

func config(p *gooidc.Provider, c identity.OIDCClient) *oauth2.Config {
	return &oauth2.Config{
		ClientID: c.ClientID, ClientSecret: c.ClientSecret, Endpoint: p.Endpoint(),
		RedirectURL: c.RedirectURI, Scopes: c.Scopes,
	}
}

// AuthURL implements identity.OIDC.
func (rp *RelyingParty) AuthURL(ctx context.Context, c identity.OIDCClient, state, nonce, verifier string) (string, error) {
	p, err := rp.provider(ctx, c.Issuer, false)
	if err != nil {
		return "", err
	}
	return config(p, c).AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), gooidc.Nonce(nonce)), nil
}

// Exchange implements identity.OIDC.
func (rp *RelyingParty) Exchange(
	ctx context.Context, c identity.OIDCClient, code, verifier, nonce string,
) (map[string]any, error) {
	p, err := rp.provider(ctx, c.Issuer, false)
	if err != nil {
		return nil, err
	}
	tok, err := config(p, c).Exchange(context.WithValue(ctx, oauth2.HTTPClient, rp.client), code,
		oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("%w: the token endpoint: %w", ErrProvider, err)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return nil, fmt.Errorf("%w: the token endpoint answered no id_token", ErrProvider)
	}
	// go-oidc checks the signature against the issuer's keys, the
	// algorithm, iss, aud and exp; the nonce is this attempt's to check.
	// The provider's own key set is kept with it, so keys are fetched
	// once, with this party's client, not at every sign-in.
	id, err := p.Verifier(&gooidc.Config{
		ClientID: c.ClientID, SupportedSigningAlgs: algorithms, Now: rp.now,
	}).Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrToken, err)
	}
	if subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(nonce)) != 1 {
		return nil, fmt.Errorf("%w: the nonce is not this sign-in's", ErrToken)
	}
	var claims map[string]any
	if err := id.Claims(&claims); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrToken, err)
	}
	return claims, nil
}

// Discover implements identity.OIDC, always reading the document afresh.
func (rp *RelyingParty) Discover(ctx context.Context, issuer string) error {
	_, err := rp.provider(ctx, issuer, true)
	return err
}
