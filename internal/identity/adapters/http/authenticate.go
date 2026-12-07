// Package http works out who each request is from, and refuses it before
// any handler runs unless the route's rule lets that principal through.
package http

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/authz"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/httpkit"
)

// Need is what a route asks of its caller.
type Need int

// Needs.
const (
	// Anyone may call it, signed in or not: the sign-in page and its
	// assets, the brand, health.
	Anyone Need = iota
	// SignedIn needs a person or application, whatever they may do.
	SignedIn
	// Holds needs the capability the rule names.
	Holds
)

// Rule is a route's need. Page marks a page a browser navigates to, which
// sends someone not signed in to the sign-in page instead of a 401.
//
// A rule that Holds a capability may name what the request acts on: a
// place, or a plan, which is held from its floor. The capability must then
// be held there, not just somewhere. Without a target, holding it anywhere
// lets the request through, and the handler narrows what it returns.
type Rule struct {
	Need       Need
	Capability api.Capability
	Page       bool
	Place      *api.Place
	Plan       string
}

// Authorizer decides where a principal holds a capability. The Identity
// module is one; without one, rules are only checked for the capability.
type Authorizer interface {
	api.Authorizer
	PlanPlace(ctx context.Context, planID string) (api.Place, error)
}

// Policy is the rule for a request; path is its path, cleaned of dot
// segments and repeated slashes, which is what the file server will read.
type Policy func(r *http.Request, path string) Rule

// LoginPage is where a browser is sent to sign in.
const LoginPage = "/login.html"

// Authenticate puts the request's principal in its context and enforces
// policy.
//
// A bearer token that doesn't work is refused outright rather than treated
// as no credentials, so a revoked token fails loudly. A session cookie that
// no longer works is cleared and the request continues anonymously, so an
// expired session lands on the sign-in page.
//
// Writes made with a session cookie need the X-Spaceweave header, which no
// other site's page can add without the browser asking this server first
// (and it never agrees), and an Origin, when the browser sends one, of this
// host: together with SameSite=Lax that stops cross-site request forgery.
func Authenticate(auth api.Authenticator, policy Policy, log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := api.WithSecure(r.Context(), api.IsSecure(r))
			rule := policy(r, path.Clean("/"+r.URL.Path))
			var (
				p   api.Principal
				err error
			)
			bearer, hasBearer := bearerOf(r)
			secret := api.SessionSecret(r)
			switch {
			case hasBearer:
				if p, err = auth.Token(ctx, bearer); err != nil {
					unauthorized(w, log, err)
					return
				}
			case secret != "":
				p, err = auth.Session(ctx, secret)
				if errors.Is(err, api.ErrUnauthenticated) {
					w.Header().Add("Set-Cookie", api.ClearedCookie(ctx))
					secret = ""
					p, err = anonymous(r, auth, rule)
				}
				if err == nil {
					ctx = api.WithSessionSecret(ctx, secret)
				}
			default:
				p, err = anonymous(r, auth, rule)
			}
			if err != nil {
				unavailable(w, log, err)
				return
			}
			if p.Via == api.ViaSession && !safe(r.Method) && !sameSite(r) {
				httpkit.WriteProblem(w, http.StatusForbidden, "cross-site",
					"A signed-in browser's changes must come from this site's own pages.")
				return
			}
			if !allowed(p, rule) {
				refuse(w, r, p, rule)
				return
			}
			ctx = api.WithPrincipal(ctx, p)
			if az, ok := auth.(Authorizer); ok {
				ctx = kernel.WithAuthorizer(ctx, az)
				ok, err := allowedAt(ctx, az, rule)
				if err != nil {
					unavailable(w, log, err)
					return
				}
				if !ok {
					refuse(w, r, p, rule)
					return
				}
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func bearerOf(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return "", false
	}
	scheme, token, ok := strings.Cut(h, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", true // a credential, but not one this server takes
	}
	return strings.TrimSpace(token), true
}

// anonymous is the principal without credentials. A route anyone may call
// doesn't need to know what anonymous callers may do, so it skips asking.
func anonymous(r *http.Request, auth api.Authenticator, rule Rule) (api.Principal, error) {
	if rule.Need == Anyone {
		return api.Principal{Kind: api.KindAnonymous, Via: api.ViaAnonymous, Capabilities: []api.Capability{}}, nil
	}
	return auth.Anonymous(r.Context()) //nolint:wrapcheck // reported as unavailable
}

func safe(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}

func sameSite(r *http.Request) bool {
	if r.Header.Get("X-Spaceweave") != "1" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

func allowed(p api.Principal, rule Rule) bool {
	switch rule.Need {
	case Anyone:
		return true
	case SignedIn:
		return p.Kind != api.KindAnonymous
	default:
		return p.Has(rule.Capability)
	}
}

// allowedAt checks the rule's target, when it has one, with the Cedar
// decision.
func allowedAt(ctx context.Context, az Authorizer, rule Rule) (bool, error) {
	if rule.Need != Holds || rule.Place == nil && rule.Plan == "" {
		return true, nil
	}
	at := rule.Place
	if at == nil {
		p, err := az.PlanPlace(ctx, rule.Plan)
		if err != nil {
			return false, fmt.Errorf("plan place: %w", err)
		}
		at = &p
	}
	d, err := az.Authorize(ctx, rule.Capability, *at)
	if err != nil {
		// A policy that fails to evaluate refuses, as Cedar's own errors
		// do, rather than answering 503 and inviting a retry.
		if errors.Is(err, authz.ErrEvaluation) {
			return false, nil
		}
		return false, fmt.Errorf("authorize: %w", err)
	}
	return d.Allowed, nil
}

func refuse(w http.ResponseWriter, r *http.Request, p api.Principal, rule Rule) {
	if p.Kind != api.KindAnonymous {
		httpkit.WriteProblem(w, http.StatusForbidden, "forbidden", "You don't have permission to do that.")
		return
	}
	if rule.Page && r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html") {
		http.Redirect(w, r, LoginPage+"?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
		return
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="spaceweave"`)
	httpkit.WriteProblem(w, http.StatusUnauthorized, "unauthorized", "Sign in, or send a token as a bearer credential.")
}

func unauthorized(w http.ResponseWriter, log *slog.Logger, err error) {
	if !errors.Is(err, api.ErrUnauthenticated) {
		unavailable(w, log, err)
		return
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="spaceweave", error="invalid_token"`)
	httpkit.WriteProblem(w, http.StatusUnauthorized, "unauthorized", "The token is not valid; it may have expired or been revoked.")
}

func unavailable(w http.ResponseWriter, log *slog.Logger, err error) {
	log.Error("sign-in unavailable", "err", err)
	httpkit.WriteProblem(w, http.StatusServiceUnavailable, "temporarily-unavailable", "Sign-in is temporarily unavailable.")
}
