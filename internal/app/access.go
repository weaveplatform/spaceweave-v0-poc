package app

import (
	"net/http"
	"strings"

	idhttp "github.com/weaveplatform/spaceweave/internal/identity/adapters/http"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
)

var (
	anyone   = idhttp.Rule{Need: idhttp.Anyone}
	signedIn = idhttp.Rule{Need: idhttp.SignedIn}
)

func holds(c idapi.Capability) idhttp.Rule { return idhttp.Rule{Need: idhttp.Holds, Capability: c} }

func page(r idhttp.Rule) idhttp.Rule {
	r.Page = true
	return r
}

// publicFiles are the site files anyone may load: the sign-in, first-user
// and invitation pages and what they need. The site's scripts and styles
// are code, not data, so they are public too. Everything else the site
// folder holds needs plans.view, so a file reached by another spelling of
// its path (a different case, an encoded slash) is refused rather than
// served: the rule looks only at the cleaned path, and a path this list
// doesn't name exactly falls to the default.
var publicFiles = map[string]bool{
	"/login.html": true, "/setup.html": true, "/accept.html": true,
	"/styles.css": true, "/admin.css": true,
}

// access is who may make each request. The module behind a route checks
// again (an operator handler asks identity for identity.manage itself);
// this decides who reaches it at all, and is the only check on files.
func access(r *http.Request, path string) idhttp.Rule {
	write := r.Method != http.MethodGet && r.Method != http.MethodHead
	switch {
	case path == "/healthz":
		return anyone
	case strings.HasPrefix(path, "/operator/"):
		return operatorAccess(strings.TrimPrefix(path, "/operator/v1"))
	case path == "/api/v1/setup", path == "/api/v1/session", path == "/api/v1/invitations/accept",
		path == "/api/v1/sign-in-options", strings.HasPrefix(path, "/auth/"):
		return anyone
	case strings.HasPrefix(path, "/api/v1/branding") && !write:
		return anyone // the sign-in page wears the brand
	case path == "/api/v1/me" || strings.HasPrefix(path, "/api/v1/me/"):
		return signedIn
	case path == "/api" || strings.HasPrefix(path, "/api/"):
		return planAccess(path, write)
	case publicFiles[path] || strings.HasPrefix(path, "/js/"):
		return anyone
	case path == "/admin.html":
		return page(signedIn)
	}
	return page(holds(idapi.PlansView)) // the viewer, generated plans, any other file
}

// planAccess: reading plans needs plans.view, approving or sending one back
// plans.review, and every other change plans.edit.
func planAccess(path string, write bool) idhttp.Rule {
	switch {
	case !write:
		return holds(idapi.PlansView)
	case strings.HasSuffix(path, "/approve"), strings.HasSuffix(path, "/reject"):
		return holds(idapi.PlansReview)
	}
	return holds(idapi.PlansEdit)
}

func operatorAccess(path string) idhttp.Rule {
	first, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	switch first {
	case "runtime":
		return holds(idapi.SystemView)
	case "branding":
		return holds(idapi.BrandingManage)
	case "places", "organisation", "sites", "buildings", "floors":
		return holds(idapi.PlacesManage)
	}
	return holds(idapi.IdentityManage) // people, roles, tokens, settings, and anything unknown
}
