package http

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
)

// SSO serves the browser's way through single sign-on: GET
// /auth/sign-in/{provider}?next= sends it to the provider, and the
// provider sends it back to api.CallbackPath, which signs it in and goes on
// to next. A refusal goes back to the sign-in page with ?error= naming
// the reason, which the page explains; the detail is only logged and
// audited.
func SSO(svc api.Service, log *slog.Logger) http.Handler {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The callback's address holds a code: keep it out of caches
			// and of the Referer the next page would send.
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			next.ServeHTTP(w, r)
		})
	})
	r.Get(api.SSOStartPath+"{provider}", func(w http.ResponseWriter, r *http.Request) {
		next := r.URL.Query().Get("next")
		start, err := svc.StartSSO(r.Context(), chi.URLParam(r, "provider"), redirectURI(r), next)
		if err != nil {
			refused(w, r, log, err, next)
			return
		}
		w.Header().Add("Set-Cookie", api.SSOCookie(r.Context(), start))
		http.Redirect(w, r, start.RedirectTo, http.StatusSeeOther)
	})
	r.Get(api.CallbackPath, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		w.Header().Add("Set-Cookie", api.ClearedSSOCookie(r.Context()))
		s, next, err := svc.FinishSSO(r.Context(), api.SSOReturn{
			Secret: api.SSOSecret(r), State: q.Get("state"), Code: q.Get("code"), Error: q.Get("error"),
		})
		if err != nil {
			refused(w, r, log, err, next)
			return
		}
		w.Header().Add("Set-Cookie", api.SessionCookie(r.Context(), s))
		http.Redirect(w, r, next, http.StatusSeeOther)
	})
	return r
}

// redirectURI is the callback on the address the browser used. A forged
// Host gains nothing: the provider sends the code only to a redirect URI
// registered with it.
func redirectURI(r *http.Request) string {
	scheme := "http"
	if api.IsSecure(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host + api.CallbackPath
}

func refused(w http.ResponseWriter, r *http.Request, log *slog.Logger, err error, next string) {
	reason := api.SSOUnavailable
	var sso *api.SSOError
	if errors.As(err, &sso) {
		reason = sso.Reason
		log.Info("single sign-on refused", "reason", sso.Reason, "detail", sso.Detail)
	} else {
		log.Error("single sign-on unavailable", "err", err)
	}
	q := url.Values{"error": {reason}}
	if next != "" && next != "/" {
		q.Set("next", next)
	}
	http.Redirect(w, r, LoginPage+"?"+q.Encode(), http.StatusSeeOther)
}
