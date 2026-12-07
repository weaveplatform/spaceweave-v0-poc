package app

import (
	"net/http"
	"strings"

	idhttp "github.com/weaveplatform/spaceweave/internal/identity/adapters/http"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

var (
	anyone   = idhttp.Rule{Need: idhttp.Anyone}
	signedIn = idhttp.Rule{Need: idhttp.SignedIn}
)

func holds(c idapi.Capability) idhttp.Rule { return idhttp.Rule{Need: idhttp.Holds, Capability: c} }

// holdsAt needs c at a place, or above it.
func holdsAt(c idapi.Capability, at kernel.Place) idhttp.Rule {
	r := holds(c)
	r.Place = &at
	return r
}

// holdsFor needs c at the floor a plan is on.
func holdsFor(c idapi.Capability, planID string) idhttp.Rule {
	r := holds(c)
	r.Plan = planID
	return r
}

// segment is the n-th part of a path, counting from 0 after the leading
// slash, or "".
func segment(path string, n int) string {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if n < len(parts) {
		return parts[n]
	}
	return ""
}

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
	case strings.HasPrefix(path, "/generated/"):
		return page(generatedAccess(path))
	}
	return page(holds(idapi.PlansView)) // the viewer and any other file
}

// generatedAccess: a plan's generated files need plans.view at its floor;
// the catalogue, which names every plan, needs it everywhere.
func generatedAccess(path string) idhttp.Rule {
	if id := segment(path, 1); id != "" && segment(path, 2) != "" {
		return holdsFor(idapi.PlansView, id)
	}
	return holdsAt(idapi.PlansView, kernel.Organisation)
}

// planAccess: reading plans needs plans.view, approving or sending one back
// plans.review, and every other change plans.edit, each at the floor the
// plan is on. A new plan is on no floor yet, so uploading one needs
// plans.edit across the organisation. Lists need the capability somewhere,
// and show only what it covers.
func planAccess(path string, write bool) idhttp.Rule {
	c := idapi.PlansEdit
	switch {
	case !write:
		c = idapi.PlansView
	case strings.HasSuffix(path, "/approve"), strings.HasSuffix(path, "/reject"):
		c = idapi.PlansReview
	}
	// /api/v1/floorplans/{id}/… and the older /api/plans/{id}/….
	var id string
	switch {
	case strings.HasPrefix(path, "/api/v1/floorplans"):
		id = segment(path, 3)
	case strings.HasPrefix(path, "/api/plans"):
		id = segment(path, 2)
	}
	switch {
	case id != "":
		return holdsFor(c, id)
	case write && (path == "/api/v1/floorplans" || path == "/api/plans"):
		return holdsAt(c, kernel.Organisation)
	}
	return holds(c)
}

func operatorAccess(path string) idhttp.Rule {
	first, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	switch first {
	case "runtime":
		return holds(idapi.SystemView)
	case "branding":
		return holds(idapi.BrandingManage)
	case "places":
		return holds(idapi.PlacesManage) // the list shows only where it is held
	case "organisation":
		return holdsAt(idapi.PlacesManage, kernel.Organisation)
	case "sites", "buildings", "floors":
		// /sites makes a site, which needs the organisation; /sites/{id}
		// and what is made beneath it need that site, and so on down.
		id := segment(path, 1)
		if id == "" {
			return holdsAt(idapi.PlacesManage, kernel.Organisation)
		}
		kind := map[string]kernel.PlaceKind{"sites": kernel.PlaceSite, "buildings": kernel.PlaceBuilding, "floors": kernel.PlaceFloor}[first]
		return holdsAt(idapi.PlacesManage, kernel.Place{Kind: kind, ID: id})
	}
	return holds(idapi.IdentityManage) // people, roles, tokens, settings, and anything unknown
}
