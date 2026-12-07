package api

import (
	"context"
	"net/http"
	"time"
)

// The session cookie's names. On HTTPS the __Host- prefix makes the browser
// refuse it unless it is Secure, for this host only and the whole site, so
// a sibling subdomain can't plant or overwrite it. Plain HTTP (local use)
// can't have that prefix, so it has the bare name.
const (
	CookieName       = "spaceweave_session"
	SecureCookieName = "__Host-" + CookieName
	// SSOCookieName carries a single sign-on attempt's secret while the
	// browser is at the provider.
	SSOCookieName       = "spaceweave_sso"
	SecureSSOCookieName = "__Host-" + SSOCookieName
)

type secureKey struct{}

// WithSecure is ctx noting whether the request came over HTTPS, so a
// handler sets the cookie the browser will keep.
func WithSecure(ctx context.Context, secure bool) context.Context {
	return context.WithValue(ctx, secureKey{}, secure)
}

// SecureFrom reports whether the request came over HTTPS, for the
// sw:SecureTransport condition key.
func SecureFrom(ctx context.Context) bool { return secure(ctx) }

func secure(ctx context.Context) bool {
	s, _ := ctx.Value(secureKey{}).(bool)
	return s
}

// IsSecure reports whether r came over HTTPS, directly or through a proxy
// that says so. Trusting the proxy's word here only ever makes the cookie
// stricter, so a forged header gains nothing.
func IsSecure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// SessionCookie is the Set-Cookie value that signs a browser in.
// HttpOnly keeps it from scripts; SameSite=Lax keeps other sites' forms
// from sending it with a POST.
func SessionCookie(ctx context.Context, s Session) string {
	c := cookie(ctx) //nolint:gosec // HttpOnly and SameSite always; Secure on HTTPS, where the browser keeps it
	c.Value, c.Expires = s.Secret, s.ExpiresAt
	return c.String()
}

// ClearedCookie is the Set-Cookie value that signs a browser out.
func ClearedCookie(ctx context.Context) string {
	c := cookie(ctx) //nolint:gosec // as SessionCookie
	c.MaxAge, c.Expires = -1, time.Unix(0, 0)
	return c.String()
}

func cookie(ctx context.Context) *http.Cookie { return named(ctx, CookieName) }

func named(ctx context.Context, name string) *http.Cookie {
	c := &http.Cookie{Name: name, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode}
	if secure(ctx) {
		c.Name, c.Secure = "__Host-"+name, true
	}
	return c
}

// SSOCookie is the Set-Cookie value that keeps a single sign-on attempt
// while the browser is at the provider. SameSite=Lax still sends it when
// the provider sends the browser back, which is a top-level GET.
func SSOCookie(ctx context.Context, s SSOStart) string {
	c := named(ctx, SSOCookieName) //nolint:gosec // as SessionCookie
	c.Value, c.Expires = s.Secret, s.ExpiresAt
	return c.String()
}

// ClearedSSOCookie is the Set-Cookie value that ends an attempt's cookie.
func ClearedSSOCookie(ctx context.Context) string {
	c := named(ctx, SSOCookieName) //nolint:gosec // as SessionCookie
	c.MaxAge, c.Expires = -1, time.Unix(0, 0)
	return c.String()
}

// SSOSecret is the attempt cookie r carries, under either name.
func SSOSecret(r *http.Request) string {
	for _, name := range []string{SecureSSOCookieName, SSOCookieName} {
		if c, err := r.Cookie(name); err == nil && c.Value != "" {
			return c.Value
		}
	}
	return ""
}

// SessionSecret is the session cookie r carries, under either name.
func SessionSecret(r *http.Request) string {
	for _, name := range []string{SecureCookieName, CookieName} {
		if c, err := r.Cookie(name); err == nil && c.Value != "" {
			return c.Value
		}
	}
	return ""
}

type sessionKey struct{}

// WithSessionSecret is ctx carrying the request's session secret, so
// signing out can end the session the cookie names.
func WithSessionSecret(ctx context.Context, secret string) context.Context {
	return context.WithValue(ctx, sessionKey{}, secret)
}

// SessionSecretFrom is the session secret ctx carries, or "".
func SessionSecretFrom(ctx context.Context) string {
	s, _ := ctx.Value(sessionKey{}).(string)
	return s
}
