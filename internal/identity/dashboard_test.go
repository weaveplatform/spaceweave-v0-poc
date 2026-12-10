package identity_test

import (
	"context"
	"errors"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

var errDashboardPolicy = errors.New("dashboard policy unavailable")

type dashboardAuthority func(kernel.Action, kernel.SRN) error

func (authorize dashboardAuthority) Authorize(_ context.Context, action kernel.Action, srn kernel.SRN) (kernel.Decision, error) {
	if err := authorize(action, srn); err != nil {
		return kernel.Decision{}, err
	}
	return kernel.Decision{Outcome: kernel.Allowed}, nil
}

func (dashboardAuthority) Places(context.Context) (kernel.PlaceTree, error) {
	return kernel.PlaceTree{}, nil
}

func TestUnitDashboardIdentityDistinguishesAuthorityAndStorageFailures(t *testing.T) {
	k := newKit(t, "sqlite:"+sqldb.Memory)
	admin := k.setUp(t)
	for _, tc := range []struct {
		name string
		ctx  context.Context
		kind error
	}{
		{"anonymous", t.Context(), kernel.ErrUnauthenticated},
		{"application", kernel.WithPrincipal(t.Context(), kernel.Principal{ID: "app", Kind: kernel.KindApplication}), kernel.ErrForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := k.m.DashboardView(tc.ctx); !errors.Is(err, tc.kind) {
				t.Fatalf("view error = %v, want %v", err, tc.kind)
			}
			if _, err := k.m.SaveDashboardView(tc.ctx, 0, nil); !errors.Is(err, tc.kind) {
				t.Fatalf("save error = %v, want %v", err, tc.kind)
			}
		})
	}
	if _, err := k.m.DashboardEntries(t.Context(), kernel.ResUser); !errors.Is(err, kernel.ErrForbidden) {
		t.Fatalf("missing decision context: %v", err)
	}
	if _, err := k.m.DashboardEntries(admin, kernel.ResPlan); !errors.Is(err, kernel.ErrInvalid) {
		t.Fatalf("wrong directory kind: %v", err)
	}
	person, ok := kernel.PrincipalFrom(admin)
	if !ok {
		t.Fatal("missing setup principal")
	}
	for _, tc := range []struct {
		name   string
		failAt kernel.SRN
	}{
		{"collection decision", kernel.IdentitySRN(kernel.ResUser, "*")},
		{"resource decision", kernel.IdentitySRN(kernel.ResUser, person.ID)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := kernel.WithAuthorizer(admin, dashboardAuthority(func(_ kernel.Action, srn kernel.SRN) error {
				if srn == tc.failAt {
					return errDashboardPolicy
				}
				return nil
			}))
			if _, err := k.m.DashboardEntries(ctx, kernel.ResUser); !errors.Is(err, errDashboardPolicy) {
				t.Fatalf("authorization failure appeared as an empty source: %v", err)
			}
		})
	}

	if err := k.out.DB().Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := k.m.DashboardView(admin); err == nil {
		t.Fatal("closed layout storage appeared as a new view")
	}
	ctx := kernel.WithAuthorizer(admin, dashboardAuthority(func(kernel.Action, kernel.SRN) error { return nil }))
	for _, kind := range []kernel.ResourceType{kernel.ResUser, kernel.ResGroup, kernel.ResPolicy} {
		t.Run(string(kind), func(t *testing.T) {
			entries, err := k.m.DashboardEntries(ctx, kind)
			if err != nil || !entries.Eligible || entries.Unavailable == nil || len(entries.Rows) != 0 {
				t.Fatalf("closed directory storage did not produce an unavailable bucket: %+v, %v", entries, err)
			}
		})
	}
}
