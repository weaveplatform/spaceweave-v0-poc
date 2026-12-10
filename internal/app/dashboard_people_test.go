package app

import (
	"testing"
	"time"

	"github.com/weaveplatform/spaceweave/internal/dashboard"
	dashapi "github.com/weaveplatform/spaceweave/internal/dashboard/api"
	"github.com/weaveplatform/spaceweave/internal/identity"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/password"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	idstore "github.com/weaveplatform/spaceweave/internal/identity/store"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

func TestUnitDashboardIdentityResponsibilities(t *testing.T) {
	db, err := sqldb.Open(t.Context(), "sqlite:"+sqldb.Memory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(t.Context(), idstore.Migrations()); err != nil {
		t.Fatal(err)
	}
	store := idstore.New(db)
	for _, u := range []idapi.User{
		{ID: "visible", Name: "Visible", Email: "visible@example.test", Status: idapi.StatusActive, Source: idapi.SourceLocal},
		{ID: "hidden", Name: "Hidden", Email: "hidden@example.test", Status: idapi.StatusActive, Source: idapi.SourceLocal},
		{ID: "invited", Name: "Invited", Email: "invited@example.test", Status: idapi.StatusInvited, Source: idapi.SourceLocal},
	} {
		if err := store.CreateUser(t.Context(), idstore.UserRecord{User: u}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	people, err := identity.New(identity.Deps{Store: store, Hasher: password.New(password.Cheap)})
	if err != nil {
		t.Fatal(err)
	}
	work, _, _ := dashboardFixture(t)
	directory := dashboardDirectory{source: people}
	service, err := dashboard.New(work.sites, []dashapi.CardSource{directory.card()})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		grant dashboardGrant
		want  map[dashapi.BucketID]int
	}{
		{"readonly people", func(a kernel.Action, _ kernel.SRN) bool {
			return a == kernel.GetUser || a == kernel.ListUsers
		}, nil},
		{"group only", func(a kernel.Action, srn kernel.SRN) bool {
			return srn == kernel.IdentitySRN(kernel.ResGroup, "viewer") &&
				(a == kernel.ListGroups || a == kernel.GetGroup || a == kernel.AddUserToGroup)
		}, map[dashapi.BucketID]int{dashboardGroups: 1}},
		{"row deny", func(a kernel.Action, srn kernel.SRN) bool {
			if srn == kernel.IdentitySRN(kernel.ResUser, "hidden") && a == kernel.GetUser {
				return false
			}
			return a == kernel.GetUser || a == kernel.ListUsers || a == kernel.UpdateUser
		}, map[dashapi.BucketID]int{dashboardActive: 1, dashboardInvited: 1, dashboardDisabled: 0}},
		{"collection invite", func(a kernel.Action, srn kernel.SRN) bool {
			return a == kernel.GetUser || a == kernel.ListUsers || a == kernel.CreateUser && srn == kernel.IdentitySRN(kernel.ResUser, "*")
		}, map[dashapi.BucketID]int{dashboardActive: 2, dashboardInvited: 1, dashboardDisabled: 0}},
		{"resource invite is not collection authority", func(a kernel.Action, srn kernel.SRN) bool {
			return a == kernel.GetUser || a == kernel.ListUsers || a == kernel.CreateUser && srn == kernel.IdentitySRN(kernel.ResUser, "visible")
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := directory.bind(work.bind(dashboardAppContext(t, tc.grant)))
			snapshot, err := service.Snapshot(ctx, dashapi.Scope{})
			if err != nil {
				t.Fatal(err)
			}
			got := dashboardCounts(snapshot)[dashapi.PeopleAccess]
			if len(got) != len(tc.want) {
				t.Fatalf("people buckets: got %v, want %v", got, tc.want)
			}
			for bucket, want := range tc.want {
				if count, ok := got[bucket]; !ok || count != want {
					t.Fatalf("bucket %s: got %v, want count %d", bucket, got, want)
				}
				page, err := service.Items(ctx, dashapi.PageRequest{Card: dashapi.PeopleAccess, Bucket: bucket})
				if err != nil || len(page.Items) != want {
					t.Fatalf("directory page: %+v, %v", page, err)
				}
			}
		})
	}
}
