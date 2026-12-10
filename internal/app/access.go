package app

import (
	"net/http"
	"strings"

	idhttp "github.com/weaveplatform/spaceweave/internal/identity/adapters/http"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

var (
	anyone   = idhttp.Rule{Need: idhttp.Anyone}
	signedIn = idhttp.Rule{Need: idhttp.SignedIn}
)

// acts needs action somewhere; the handler filters what it lists.
func acts(a kernel.Action) idhttp.Rule { return idhttp.Rule{Need: idhttp.Acts, Action: a} }

// actsOn needs action on the fixed resource s.
func actsOn(a kernel.Action, s kernel.SRN) idhttp.Rule {
	r := acts(a)
	r.SRN = s
	return r
}

// actsOnPlan needs action on the plan's SRN, which says where it is.
func actsOnPlan(a kernel.Action, planID string) idhttp.Rule {
	r := acts(a)
	r.Plan = planID
	return r
}

func actsAt(a kernel.Action, kind kernel.PlaceKind, id string) idhttp.Rule {
	r := acts(a)
	r.Place = &kernel.Place{Kind: kind, ID: id}
	return r
}

// anyOf needs some action of service; the module decides precisely.
func anyOf(service string) idhttp.Rule { return idhttp.Rule{Need: idhttp.Acts, Service: service} }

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
// folder holds needs floorplans:ListFloorPlans, so a file reached by
// another spelling of its path (a different case, an encoded slash) is
// refused rather than served: the rule looks only at the cleaned path, and
// a path this list doesn't name exactly falls to the default.
var publicFiles = map[string]bool{
	"/login.html": true, "/setup.html": true, "/accept.html": true,
	"/styles.css": true, "/admin.css": true,
}

// allPlans is the resource of actions on plans as a whole: uploading,
// which puts a plan on no floor, and reading the whole catalogue.
const allPlans = kernel.SRN("srn:spaceweave:floorplans::plan/*")

// access is who may make each request: the action each route is, and the
// resource when its path names one. A list is let through on the coarse
// check and filtered item by item by its handler; the Identity module
// decides its own routes precisely.
func access(r *http.Request, path string) idhttp.Rule {
	write := r.Method != http.MethodGet && r.Method != http.MethodHead
	switch {
	case path == "/healthz":
		return anyone
	case strings.HasPrefix(path, "/operator/"):
		return operatorAccess(r.Method, strings.TrimPrefix(path, "/operator/v1"))
	case path == "/api/v1/setup", path == "/api/v1/session", path == "/api/v1/invitations/accept",
		path == "/api/v1/sign-in-options", strings.HasPrefix(path, "/auth/"):
		return anyone
	case strings.HasPrefix(path, "/api/v1/branding") && !write:
		return anyone // the sign-in page wears the brand
	case path == "/api/v1/me" || strings.HasPrefix(path, "/api/v1/me/"), path == "/api/v1/actions":
		return signedIn
	case path == "/api/v1/policy-simulator":
		return acts(kernel.SimulatePolicy)
	case strings.HasPrefix(path, "/api/v1/"):
		return productAccess(r.Method, strings.TrimPrefix(path, "/api/v1"))
	case path == "/api" || strings.HasPrefix(path, "/api/"):
		return legacyAccess(r.Method, strings.TrimPrefix(path, "/api"))
	case publicFiles[path] || strings.HasPrefix(path, "/js/"):
		return anyone
	case path == "/admin.html":
		return page(signedIn)
	case strings.HasPrefix(path, "/generated/"):
		if id := segment(path, 1); id != "" && segment(path, 2) != "" {
			return page(actsOnPlan(kernel.GetFloorPlan, id))
		}
		// The catalogue lists every plan, so only someone who may list
		// every plan reads it; the viewer falls back to the filtered API.
		return page(actsOn(kernel.ListFloorPlans, allPlans))
	}
	return page(acts(kernel.ListFloorPlans)) // the viewer and any other file
}

// planActions are the actions of a plan's sub-resources and verbs.
func planAction(method, sub string) kernel.Action {
	switch {
	case method == http.MethodGet || method == http.MethodHead:
		return kernel.GetFloorPlan
	case sub == "approve":
		return kernel.ApproveFloorPlan
	case sub == "reject":
		return kernel.RejectFloorPlan
	case sub == "retrace", sub == "retry":
		return kernel.RetraceFloorPlan
	case sub == "" && method == http.MethodDelete:
		return kernel.DeleteFloorPlan
	}
	return kernel.UpdateFloorPlan // edits, files
}

func productAccess(method, path string) idhttp.Rule {
	read := method == http.MethodGet || method == http.MethodHead
	switch first := segment(path, 0); {
	case first == "floorplans" && segment(path, 1) == "":
		if read {
			return acts(kernel.ListFloorPlans)
		}
		return actsOn(kernel.UploadFloorPlan, allPlans)
	case first == "floorplans":
		if segment(path, 2) == "permissions" {
			return actsOnPlan(kernel.GetFloorPlan, segment(path, 1))
		}
		return actsOnPlan(planAction(method, segment(path, 2)), segment(path, 1))
	case first == "layer-profiles" && !read:
		return acts(kernel.UpdateFloorPlan)
	}
	return acts(kernel.ListFloorPlans) // places, info, layer profiles: what the viewer reads
}

// legacyAccess is the older /api routes the viewer's editor still uses.
func legacyAccess(method, path string) idhttp.Rule {
	if segment(path, 0) == "plans" && segment(path, 1) != "" {
		return actsOnPlan(planAction(method, segment(path, 2)), segment(path, 1))
	}
	if path == "/plans" {
		return actsOn(kernel.UploadFloorPlan, allPlans)
	}
	if segment(path, 0) == "profiles" && method != http.MethodGet {
		return acts(kernel.UpdateFloorPlan)
	}
	return acts(kernel.ListFloorPlans)
}

var placeKinds = map[string]kernel.PlaceKind{"sites": kernel.PlaceSite, "buildings": kernel.PlaceBuilding, "floors": kernel.PlaceFloor}

// placeActions are each place kind's update and delete, and the action a
// POST to its children's collection is.
var placeActions = map[kernel.PlaceKind][3]kernel.Action{
	kernel.PlaceSite:     {kernel.UpdateSite, kernel.DeleteSite, kernel.CreateBuilding},
	kernel.PlaceBuilding: {kernel.UpdateBuilding, kernel.DeleteBuilding, kernel.CreateFloor},
	kernel.PlaceFloor:    {kernel.UpdateFloor, kernel.DeleteFloor, kernel.AssignFloorPlan},
}

func operatorAccess(method, path string) idhttp.Rule {
	first, id, sub := segment(path, 0), segment(path, 1), segment(path, 2)
	switch first {
	case "dashboard":
		return idhttp.Rule{Need: idhttp.Person}
	case "runtime":
		return actsOn(kernel.GetRuntimeDiagnostics, kernel.RuntimeSRN)
	case "events", "event-types", "event-subscriptions":
		return anyOf("events") // the audit log and subscriptions: the module decides
	case "branding":
		return actsOn(kernel.UpdateBranding, kernel.BrandSRN)
	case "places":
		return acts(kernel.ListSites) // the list shows only what may be seen
	case "organisation":
		return actsOn(kernel.UpdateOrganisation, kernel.OrganisationSRN)
	case "sites", "buildings", "floors":
		kind := placeKinds[first]
		switch {
		case id == "":
			return actsOn(kernel.CreateSite, kernel.OrganisationSRN)
		case sub != "" && kind == kernel.PlaceFloor && method == http.MethodDelete:
			return actsAt(kernel.UnassignFloorPlan, kind, id)
		case sub != "":
			return actsAt(placeActions[kind][2], kind, id)
		case method == http.MethodDelete:
			return actsAt(placeActions[kind][1], kind, id)
		}
		return actsAt(placeActions[kind][0], kind, id)
	}
	return anyOf("identity") // people, groups, policies, tokens, settings: the module decides
}
