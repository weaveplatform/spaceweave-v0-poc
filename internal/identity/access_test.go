package identity_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

var (
	london     = api.Place{Kind: kernel.PlaceSite, ID: "london"}
	manchester = api.Place{Kind: kernel.PlaceSite, ID: "manchester"}
	b1         = api.Place{Kind: kernel.PlaceBuilding, ID: "b1"}
	l3         = api.Place{Kind: kernel.PlaceFloor, ID: "l3"}
	ground     = api.Place{Kind: kernel.PlaceFloor, ID: "g"}
)

// acme is London (B1: G and L3) and Manchester, with plan p1 on L3.
func acme() api.PlaceTree {
	return api.PlaceTree{
		Parent: map[api.Place]api.Place{
			london: kernel.Organisation, manchester: kernel.Organisation, b1: london, l3: b1, ground: b1,
		},
		PlanFloor: map[string]string{"p1": "l3"},
	}
}

func (k *kit) usePlaces() {
	k.m.UsePlaces(func(context.Context) (api.PlaceTree, error) { return acme(), nil })
}

// as is the person's principal as their next request would see it.
func (k *kit) as(t *testing.T, s api.Session) context.Context {
	t.Helper()
	p, err := k.m.Session(t.Context(), s.Secret)
	if err != nil {
		t.Fatal(err)
	}
	return api.WithPrincipal(t.Context(), p)
}

func (k *kit) assign(t *testing.T, admin context.Context, in api.AssignmentInput) api.Assignment {
	t.Helper()
	a, err := k.m.CreateAssignment(admin, in)
	if err != nil {
		t.Fatalf("assign %+v: %v", in, err)
	}
	return a
}

func (k *kit) allowed(t *testing.T, ctx context.Context, c api.Capability, at api.Place) api.Decision {
	t.Helper()
	d, err := k.m.Authorize(ctx, c, at)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func testAssignments(t *testing.T, k *kit) {
	k.usePlaces()
	admin := k.setUp(t)
	_, mia := k.invite(t, admin, "mia@example.com")
	miaID := mia.Principal.ID

	// A person with no assignment may do nothing anywhere.
	if d := k.allowed(t, k.as(t, mia), kernel.PlansView, l3); d.Allowed || len(d.Reasons) != 0 {
		t.Fatalf("no assignment: %+v", d)
	}

	edit := k.assign(t, admin, api.AssignmentInput{PrincipalType: api.PrincipalUser, PrincipalID: miaID, RoleID: api.RoleEditor, Scope: l3})
	if !strings.HasPrefix(edit.ID, "asg_") || edit.PrincipalName != "Person mia@example.com" || edit.Origin != api.OriginDirect ||
		edit.Scope != l3 || edit.CreatedBy == "" {
		t.Fatalf("created %+v", edit)
	}
	ctx := k.as(t, mia)
	if d := k.allowed(t, ctx, kernel.PlansEdit, l3); !d.Allowed || !slices.Equal(d.Reasons, []string{edit.ID}) {
		t.Fatalf("edit at L3: %+v", d)
	}
	for _, at := range []api.Place{ground, b1, london, kernel.Organisation, manchester} {
		if d := k.allowed(t, ctx, kernel.PlansEdit, at); d.Allowed {
			t.Fatalf("edit at %s allowed by a floor assignment", at)
		}
	}
	// Below the organisation, the editor's tokens.own isn't held.
	if p, _ := api.PrincipalFrom(ctx); p.Has(kernel.TokensOwn) || !p.Has(kernel.PlansEdit) {
		t.Fatalf("capabilities %v", p.Capabilities)
	}

	// Cascade: a site's viewer sees its floors.
	view := k.assign(t, admin, api.AssignmentInput{PrincipalType: api.PrincipalUser, PrincipalID: miaID, RoleID: api.RoleViewer, Scope: london})
	ctx = k.as(t, mia)
	if d := k.allowed(t, ctx, kernel.PlansView, ground); !d.Allowed || !slices.Equal(d.Reasons, []string{view.ID}) {
		t.Fatalf("view on G through London: %+v", d)
	}
	if d := k.allowed(t, ctx, kernel.PlansView, l3); !d.Allowed || len(d.Reasons) != 2 {
		t.Fatalf("view on L3, both assignments: %+v", d)
	}
	s, err := k.m.Scopes(ctx, kernel.PlansView)
	if err != nil || s.All || !s.Covers(l3) || !s.Covers(ground) || s.Covers(manchester) {
		t.Fatalf("scopes %+v %v", s, err)
	}
	if at, err := k.m.PlanPlace(ctx, "p1"); err != nil || at != l3 {
		t.Fatalf("p1 is on %v %v", at, err)
	}
	perms, err := k.m.MyPermissions(ctx)
	if err != nil || len(perms) != 3 || perms[0].Capability != kernel.PlansView || perms[0].Everywhere {
		t.Fatalf("permissions %+v %v", perms, err)
	}

	// Expiry: a dated assignment holds until it ends, then nothing.
	until := k.clock().Add(time.Hour)
	review := k.assign(t, admin, api.AssignmentInput{
		PrincipalType: api.PrincipalUser, PrincipalID: miaID, RoleID: reviewerRole(t, k, admin), Scope: b1, ValidUntil: &until,
	})
	if review.ValidUntil == nil || !review.ValidUntil.Equal(until) {
		t.Fatalf("until %v", review.ValidUntil)
	}
	if d := k.allowed(t, k.as(t, mia), kernel.PlansReview, ground); !d.Allowed {
		t.Fatalf("review before it ends: %+v", d)
	}
	// The administrator can ask about a time; the same person, later.
	later := until.Add(time.Minute)
	if d, err := k.m.Check(admin, api.CheckInput{UserID: miaID, Capability: kernel.PlansReview, Place: ground, At: &later}); err != nil || d.Allowed {
		t.Fatalf("check after it ends: %+v %v", d, err)
	}
	k.advance(2 * time.Hour)
	if d := k.allowed(t, k.as(t, mia), kernel.PlansReview, ground); d.Allowed {
		t.Fatalf("review after it ended: %+v", d)
	}
	// One that starts later holds nothing yet.
	from := k.clock().Add(time.Hour)
	k.assign(t, admin, api.AssignmentInput{PrincipalType: api.PrincipalUser, PrincipalID: miaID, RoleID: api.RoleEditor, Scope: manchester, ValidFrom: &from})
	if d := k.allowed(t, k.as(t, mia), kernel.PlansEdit, manchester); d.Allowed {
		t.Fatalf("before it starts: %+v", d)
	}

	// Groups: an assignment to a group holds for its members.
	group := k.assign(t, admin, api.AssignmentInput{PrincipalType: api.PrincipalGroup, PrincipalID: "manchester-team", RoleID: api.RoleViewer, Scope: manchester})
	if group.PrincipalName != "manchester-team" {
		t.Fatalf("group name %q", group.PrincipalName)
	}
	if d := k.allowed(t, k.as(t, mia), kernel.PlansView, manchester); d.Allowed {
		t.Fatal("not in the group yet")
	}
	if err := k.st.SetGroups(t.Context(), miaID, []string{"manchester-team", "", "manchester-team"}); err != nil {
		t.Fatal(err)
	}
	if d := k.allowed(t, k.as(t, mia), kernel.PlansView, manchester); !d.Allowed || !slices.Equal(d.Reasons, []string{group.ID}) {
		t.Fatalf("through the group: %+v", d)
	}
	if gs, err := k.m.Groups(admin); err != nil || !slices.Contains(gs, "manchester-team") {
		t.Fatalf("groups %v %v", gs, err)
	}

	// Application tokens hold assignments too, and lose them when revoked.
	issued, err := k.m.CreateApplicationToken(admin, api.TokenInput{Name: "kiosk", Capabilities: []api.Capability{kernel.PlansView}})
	if err != nil {
		t.Fatal(err)
	}
	app := k.assign(t, admin, api.AssignmentInput{PrincipalType: api.PrincipalApplication, PrincipalID: issued.Token.ID, RoleID: api.RoleEditor, Scope: ground})
	if app.PrincipalName != "kiosk" {
		t.Fatalf("application name %q", app.PrincipalName)
	}
	tok, err := k.m.Token(t.Context(), issued.Secret)
	if err != nil {
		t.Fatal(err)
	}
	if d := k.allowed(t, api.WithPrincipal(t.Context(), tok), kernel.PlansEdit, ground); !d.Allowed || !slices.Equal(d.Reasons, []string{app.ID}) {
		t.Fatalf("token edit on G: %+v", d)
	}
	if err := k.m.RevokeApplicationToken(admin, issued.Token.ID); err != nil {
		t.Fatal(err)
	}
	if as, _ := k.m.Assignments(admin, api.AssignmentQuery{PrincipalID: issued.Token.ID}); len(as) != 0 {
		t.Fatalf("a revoked token's assignments stay: %+v", as)
	}

	// Lists and the access check.
	mine, err := k.m.Assignments(admin, api.AssignmentQuery{PrincipalType: api.PrincipalUser, PrincipalID: miaID, RoleID: api.RoleEditor})
	if err != nil || len(mine) != 2 {
		t.Fatalf("mia's editor assignments %+v %v", mine, err)
	}
	d, err := k.m.Check(admin, api.CheckInput{UserID: miaID, Capability: kernel.PlansEdit, Place: l3})
	if err != nil || !d.Allowed || !slices.Equal(d.Reasons, []string{edit.ID}) {
		t.Fatalf("check %+v %v", d, err)
	}
	if _, err := k.m.Check(
		admin,
		api.CheckInput{UserID: miaID, Capability: "plans.fly", Place: api.Place{Kind: kernel.PlaceFloor, ID: "nowhere"}},
	); !errors.Is(
		err,
		api.ErrInvalid,
	) {
		t.Fatalf("bad check: %v", err)
	}
	if _, err := k.m.Check(admin, api.CheckInput{UserID: "usr_nobody", Capability: kernel.PlansEdit, Place: l3}); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("check a nobody: %v", err)
	}

	// Removing an assignment takes it away at once.
	if err := k.m.DeleteAssignment(admin, edit.ID); err != nil {
		t.Fatal(err)
	}
	if d := k.allowed(t, k.as(t, mia), kernel.PlansEdit, l3); d.Allowed {
		t.Fatalf("after removal: %+v", d)
	}
	if err := k.m.DeleteAssignment(admin, edit.ID); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("removed twice: %v", err)
	}

	// A disabled person may do nothing, whatever they hold.
	u, err := k.m.User(admin, miaID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.m.UpdateUser(admin, miaID, u.Version, api.UserUpdate{Status: new(api.StatusDisabled)}); err != nil {
		t.Fatal(err)
	}
	if d, err := k.m.Check(admin, api.CheckInput{UserID: miaID, Capability: kernel.PlansView, Place: london}); err != nil || d.Allowed {
		t.Fatalf("disabled: %+v %v", d, err)
	}

	audit, err := k.m.Audit(admin, 100)
	if err != nil || !slices.ContainsFunc(audit, func(e api.AuditEntry) bool { return e.Action == "assignment.create" }) ||
		!slices.ContainsFunc(audit, func(e api.AuditEntry) bool { return e.Action == "assignment.delete" }) {
		t.Fatalf("audit %v", err)
	}
}

func reviewerRole(t *testing.T, k *kit, admin context.Context) string {
	t.Helper()
	r, err := k.m.CreateRole(admin, api.RoleInput{Name: "Reviewer", Capabilities: []api.Capability{kernel.PlansView, kernel.PlansReview}})
	if err != nil {
		t.Fatal(err)
	}
	return r.ID
}

// testAssignmentRules: what can't be assigned, by whom.
func testAssignmentRules(t *testing.T, k *kit) {
	k.usePlaces()
	admin := k.setUp(t)
	_, raj := k.invite(t, admin, "raj@example.com")
	rajID := raj.Principal.ID
	people, err := k.m.CreateRole(admin, api.RoleInput{Name: "People", Capabilities: []api.Capability{kernel.IdentityManage}})
	if err != nil {
		t.Fatal(err)
	}
	past, early, late := k.clock().Add(-time.Hour), k.clock().Add(2*time.Hour), k.clock().Add(time.Hour)
	user := func(role string, at api.Place) api.AssignmentInput {
		return api.AssignmentInput{PrincipalType: api.PrincipalUser, PrincipalID: rajID, RoleID: role, Scope: at}
	}
	for name, in := range map[string]api.AssignmentInput{
		"no such person":      {PrincipalType: api.PrincipalUser, PrincipalID: "usr_nobody", RoleID: api.RoleViewer, Scope: kernel.Organisation},
		"no such token":       {PrincipalType: api.PrincipalApplication, PrincipalID: "tok_nobody", RoleID: api.RoleViewer, Scope: kernel.Organisation},
		"group without name":  {PrincipalType: api.PrincipalGroup, PrincipalID: " ", RoleID: api.RoleViewer, Scope: kernel.Organisation},
		"group name too long": {PrincipalType: api.PrincipalGroup, PrincipalID: strings.Repeat("g", 257), RoleID: api.RoleViewer, Scope: kernel.Organisation},
		"no such kind":        {PrincipalType: "robot", PrincipalID: "x", RoleID: api.RoleViewer, Scope: kernel.Organisation},
		"no such role":        user("wizard", kernel.Organisation),
		"org-only below org":  user(people.ID, london),
		"no such place":       user(api.RoleViewer, api.Place{Kind: kernel.PlaceFloor, ID: "nowhere"}),
		"not a place kind":    user(api.RoleViewer, api.Place{Kind: "room", ID: "x"}),
		"organisation by id":  user(api.RoleViewer, api.Place{Kind: kernel.PlaceOrganisation, ID: "other"}),
		"ends in the past":    {PrincipalType: api.PrincipalUser, PrincipalID: rajID, RoleID: api.RoleViewer, Scope: london, ValidUntil: &past},
		"ends before it starts": {
			PrincipalType: api.PrincipalUser, PrincipalID: rajID, RoleID: api.RoleViewer, Scope: london, ValidFrom: &early, ValidUntil: &late,
		},
	} {
		if _, err := k.m.CreateAssignment(admin, in); !errors.Is(err, api.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// An org-only role is fine across the organisation, and the
	// administrator role, having plans and places too, below it.
	k.assign(t, admin, user(people.ID, kernel.Organisation))
	k.assign(t, admin, user(api.RoleAdministrator, london))
	if _, err := k.m.CreateAssignment(admin, user(api.RoleAdministrator, london)); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("twice: %v", err)
	}
	ctx := k.as(t, raj)
	if d := k.allowed(t, ctx, kernel.IdentityManage, kernel.Organisation); !d.Allowed {
		t.Fatal("people role across the organisation")
	}
	if d := k.allowed(t, ctx, kernel.PlacesManage, b1); !d.Allowed {
		t.Fatal("administrator at London manages B1")
	}
	if d := k.allowed(t, ctx, kernel.PlacesManage, manchester); d.Allowed {
		t.Fatal("administrator at London manages Manchester")
	}

	// Nobody gives themselves a role, directly or through a group.
	adminP, _ := api.PrincipalFrom(admin)
	if _, err := k.m.CreateAssignment(admin, api.AssignmentInput{
		PrincipalType: api.PrincipalUser, PrincipalID: adminP.ID, RoleID: api.RoleViewer, Scope: london,
	}); !errors.Is(err, api.ErrConflict) || !strings.Contains(err.Error(), "themselves") {
		t.Fatalf("self: %v", err)
	}
	adminP.Groups = []string{"admins"}
	if _, err := k.m.CreateAssignment(api.WithPrincipal(t.Context(), adminP), api.AssignmentInput{
		PrincipalType: api.PrincipalGroup, PrincipalID: "admins", RoleID: api.RoleViewer, Scope: london,
	}); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("self through a group: %v", err)
	}
	// Raj, holding identity.manage, still can't escalate himself.
	if _, err := k.m.CreateAssignment(ctx, user(api.RoleAdministrator, kernel.Organisation)); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("escalation: %v", err)
	}

	// The last organisation administrator stays.
	all, err := k.m.Assignments(admin, api.AssignmentQuery{PrincipalID: adminP.ID, RoleID: api.RoleAdministrator})
	if err != nil || len(all) != 1 {
		t.Fatalf("admin's %+v %v", all, err)
	}
	if err := k.m.DeleteAssignment(admin, all[0].ID); !errors.Is(err, api.ErrConflict) || !strings.Contains(err.Error(), "last") {
		t.Fatalf("last admin: %v", err)
	}
	// A second one makes the first removable; a dated one wouldn't.
	k.assign(t, admin, user(api.RoleAdministrator, kernel.Organisation))
	if err := k.m.DeleteAssignment(admin, all[0].ID); err != nil {
		t.Fatalf("with another administrator: %v", err)
	}
}

// TestUnitAccessWithoutAdministration: assignments are for identity.manage
// holders, and a broken place tree refuses rather than guessing.
func TestUnitAccessWithoutAdministration(t *testing.T) {
	k := newKit(t, "sqlite:"+sqldb.Memory)
	admin := k.setUp(t)
	viewer, _ := k.invite(t, admin, "vic@example.com", api.RoleViewer)
	for name, call := range map[string]func(context.Context) error{
		"list":   func(c context.Context) error { _, err := k.m.Assignments(c, api.AssignmentQuery{}); return err },
		"create": func(c context.Context) error { _, err := k.m.CreateAssignment(c, api.AssignmentInput{}); return err },
		"delete": func(c context.Context) error { return k.m.DeleteAssignment(c, "asg_x") },
		"groups": func(c context.Context) error { _, err := k.m.Groups(c); return err },
		"check":  func(c context.Context) error { _, err := k.m.Check(c, api.CheckInput{}); return err },
	} {
		if err := call(viewer); !errors.Is(err, api.ErrForbidden) {
			t.Errorf("%s as a viewer: %v", name, err)
		}
		if err := call(t.Context()); !errors.Is(err, api.ErrUnauthenticated) {
			t.Errorf("%s with nobody: %v", name, err)
		}
	}
	if _, err := k.m.MyPermissions(t.Context()); !errors.Is(err, api.ErrUnauthenticated) {
		t.Fatalf("permissions with nobody: %v", err)
	}
	if d, err := k.m.Authorize(t.Context(), kernel.PlansView, kernel.Organisation); err != nil || d.Allowed {
		t.Fatalf("authorize nobody: %+v %v", d, err)
	}
	// No place tree yet: everything sits directly under the organisation.
	if at, err := k.m.PlanPlace(admin, "p1"); err != nil || at != kernel.Organisation {
		t.Fatalf("no tree: %v %v", at, err)
	}

	broken := errors.New("places unreadable")
	k.m.UsePlaces(func(context.Context) (api.PlaceTree, error) { return api.PlaceTree{}, broken })
	if _, err := k.m.Authorize(viewer, kernel.PlansView, l3); !errors.Is(err, broken) {
		t.Fatalf("authorize: %v", err)
	}
	if _, err := k.m.Scopes(viewer, kernel.PlansView); !errors.Is(err, broken) {
		t.Fatalf("scopes: %v", err)
	}
	if _, err := k.m.MyPermissions(viewer); !errors.Is(err, broken) {
		t.Fatalf("permissions: %v", err)
	}
	if _, err := k.m.CreateAssignment(admin, api.AssignmentInput{
		PrincipalType: api.PrincipalGroup, PrincipalID: "g", RoleID: api.RoleViewer, Scope: london,
	}); !errors.Is(err, api.ErrInvalid) || !strings.Contains(err.Error(), "can't be read") {
		t.Fatalf("create with no places: %v", err)
	}
	adminP, _ := api.PrincipalFrom(admin)
	if _, err := k.m.Check(admin, api.CheckInput{UserID: adminP.ID, Capability: kernel.PlansView, Place: kernel.Organisation}); !errors.Is(err, broken) {
		t.Fatalf("check: %v", err)
	}
}
