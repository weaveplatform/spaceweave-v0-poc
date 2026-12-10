// Package http works out who each request is from, and refuses it before
// any handler runs unless the route's rule lets that principal through:
// the route names the action, and the resource when the path names one,
// and the request goes ahead only if the principal's policies allow it.
package http

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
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
	// Acts needs the action the rule names: allowed on the rule's
	// resource when it names one, and otherwise allowed by some identity
	// policy somewhere, the handler then deciding item by item. With
	// Service instead of an action, any of the service's actions will do.
	Acts
	// Person needs a signed-in person, using a session or a personal token.
	Person
)

// Rule is a route's need. Page marks a page a browser navigates to, which
// sends someone not signed in to the sign-in page instead of a 401.
type Rule struct {
	Need    Need
	Action  kernel.Action
	Service string
	// The resource: a plan, a place, or a fixed SRN.
	Plan  string
	Place *kernel.Place
	SRN   kernel.SRN
	Page  bool
}

// resource is the rule's resource's SRN, or "" when it names none.
func (r Rule) resource(t kernel.PlaceTree) kernel.SRN {
	switch {
	case r.Plan != "":
		return t.PlanSRN(r.Plan)
	case r.Place != nil:
		return t.PlaceSRN(*r.Place)
	}
	return r.SRN
}

// Authorizers make the authorizer a request's handlers ask.
type Authorizers interface {
	Authorizer(ctx context.Context) kernel.Authorizer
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
			ctx = api.WithPrincipal(ctx, p)
			if az, ok := auth.(Authorizers); ok {
				ctx = kernel.WithAuthorizer(ctx, az.Authorizer(ctx))
			}
			ok, why, err := allowed(ctx, p, rule)
			if err != nil {
				log.Error("authorization failed; refusing", "path", r.URL.Path, "err", err)
			}
			if !ok {
				if rs, records := kernel.AuthorizerFrom(ctx); records && err == nil && p.Kind != api.KindAnonymous {
					if rec, ok := rs.(kernel.Refusals); ok {
						rec.Refused(ctx, why.action, why.resource, why.decision)
					}
				}
				refuse(w, r, p, rule)
				return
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
		return api.Principal{Kind: api.KindAnonymous, Via: api.ViaAnonymous, Capabilities: []api.Capability{}, Actions: []kernel.Action{}}, nil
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

// refusal is what a refused request asked for, and the decision.
type refusal struct {
	action   kernel.Action
	resource kernel.SRN
	decision kernel.Decision
}

// allowed is the coarse check, that some policy allows the action at
// all, then the decision on the resource when the rule names one. An
// error denies.
func allowed(ctx context.Context, p api.Principal, rule Rule) (bool, refusal, error) {
	no := refusal{action: rule.Action, resource: "*", decision: kernel.Decision{Outcome: kernel.ImplicitDeny, Reasons: []kernel.Reason{}}}
	switch rule.Need {
	case Anyone:
		return true, no, nil
	case SignedIn:
		return p.Kind != api.KindAnonymous, no, nil
	case Person:
		return p.Kind == api.KindUser, no, nil
	}
	if rule.Service != "" {
		no.action = kernel.Action(rule.Service + ":*")
		return slices.ContainsFunc(p.Actions, func(a kernel.Action) bool { return a.Service() == rule.Service }), no, nil
	}
	az, ok := kernel.AuthorizerFrom(ctx)
	named := rule.Plan != "" || rule.Place != nil || rule.SRN != ""
	if ok && named {
		tree, err := az.Places(ctx)
		if err != nil {
			return false, no, err //nolint:wrapcheck // logged
		}
		no.resource = rule.resource(tree)
	}
	if !p.May(rule.Action) {
		return false, no, nil
	}
	if !ok || !named {
		return true, no, nil
	}
	d, err := az.Authorize(ctx, rule.Action, no.resource)
	no.decision = d
	return d.Allowed(), no, err //nolint:wrapcheck // logged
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
