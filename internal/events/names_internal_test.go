package events

import (
	"context"
	"errors"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/events/store"
	"github.com/weaveplatform/spaceweave/internal/kernel"
	"github.com/weaveplatform/spaceweave/internal/platform/outbox"
	"github.com/weaveplatform/spaceweave/internal/platform/sqldb"
)

func TestUnitNames(t *testing.T) {
	db, err := sqldb.Open(t.Context(), "sqlite:"+sqldb.Memory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Migrate(t.Context(), store.Migrations()); err != nil {
		t.Fatal(err)
	}
	cat, _ := kernel.NewEventCatalogue()
	m, err := New(Deps{Store: store.New(db), Outbox: outbox.NewStore(db), Publisher: kernel.Discard, Catalogue: cat})
	if err != nil {
		t.Fatal(err)
	}
	m.Name(
		func(context.Context) (map[string]string, error) {
			return map[string]string{
				"user/u1": "Sam", "identity-provider/entra": "Entra", "organisation/default": "Acme",
				"floor/l3": "Level 3",
			}, nil
		},
		func(context.Context) (map[string]string, error) { return nil, errors.New("down") },
	)
	n := m.names(t.Context())
	for got, want := range map[string]string{
		n.Actor("system"):             "Spaceweave",
		n.Actor("anonymous"):          "Someone not signed in",
		n.Actor("user/u1"):            "Sam",
		n.Actor("user/u2"):            "u2",
		n.Actor("sso/entra"):          "Single sign-on through Entra",
		n.Actor("odd"):                "odd",
		n.SRN(kernel.OrganisationSRN): "Acme",
		n.SRN(kernel.SettingsSRN):     "the sign-in settings",
		n.SRN(kernel.EventLogSRN):     "the audit log",
		n.SRN("*"):                    "everything",
		n.SRN("nonsense"):             "nonsense",
		n.SRN("srn:spaceweave:places::site/lon/building/b1/floor/l3"): "Level 3",
		n.SRN("srn:spaceweave:places::site/*"):                        "every site",
		n.SRN("srn:spaceweave:places::organisation"):                  "Acme",
		n.SRN("srn:spaceweave:system::thing"):                         "thing",
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if (&names{m: m, ctx: t.Context()}).SRN(kernel.OrganisationSRN) != "Acme" {
		t.Error("organisation")
	}
	empty := &Module{dirs: nil, st: m.st, log: m.log}
	if empty.names(t.Context()).SRN(kernel.OrganisationSRN) != "the organisation" {
		t.Error("an unnamed organisation")
	}
}
