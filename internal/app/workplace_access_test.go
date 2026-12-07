package app

import (
	"context"
	"errors"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/app/config"
	idapi "github.com/weaveplatform/spaceweave/internal/identity/api"
	wpapi "github.com/weaveplatform/spaceweave/internal/workplace/api"
)

type placesErr struct{}

func (placesErr) Places(context.Context) (wpapi.Places, error) { return wpapi.Places{}, errors.New("unreadable") }

type parents struct {
	idapi.Authorizer
	got []idapi.Tuple
	err error
}

func (p *parents) SyncParents(_ context.Context, ts []idapi.Tuple) error {
	p.got = ts
	return p.err
}

func TestUnitSyncPlaceParents(t *testing.T) {
	c := config.Default()
	c.Output = t.TempDir()
	places, err := OpenWorkplace(c)
	if err != nil {
		t.Fatal(err)
	}
	site, err := places.CreateSite(t.Context(), wpapi.SiteInput{Name: "London", Timezone: "UTC"})
	if err != nil {
		t.Fatal(err)
	}
	p := &parents{}
	if err := SyncPlaceParents(t.Context(), places, p); err != nil || len(p.got) != 1 || p.got[0].Object != "site:"+site.ID {
		t.Fatalf("%+v %v", p.got, err)
	}
	if err := SyncPlaceParents(t.Context(), placesErr{}, p); err == nil {
		t.Fatal("unreadable places synced")
	}
	p.err = errors.New("database down")
	if err := SyncPlaceParents(t.Context(), places, p); err == nil {
		t.Fatal("a failed write was not reported")
	}
}
