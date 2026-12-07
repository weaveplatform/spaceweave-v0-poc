package identity

import (
	"context"
	"errors"
	"fmt"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/core"
	"github.com/weaveplatform/spaceweave/internal/identity/store"
)

// DemoPerson is a local person a demonstration signs in as.
type DemoPerson struct {
	Name     string `yaml:"name"`
	Email    string `yaml:"email"`
	Password string `yaml:"password"`
}

// DemoPeople makes each person who doesn't exist yet and returns everyone's
// id by email. It skips invitations, so it is for a throwaway installation
// run from its own server, never one people use; someone who already
// exists keeps the password they have.
func (m *Module) DemoPeople(ctx context.Context, people []DemoPerson) (map[string]string, error) {
	ids := map[string]string{}
	for _, d := range people {
		email := core.Email(d.Email)
		if u, err := m.st.UserByEmail(ctx, email); err == nil {
			ids[email] = u.ID
			continue
		} else if !errors.Is(err, api.ErrNotFound) {
			return nil, err //nolint:wrapcheck // the store names it
		}
		problems := core.CheckUser(api.UserInput{Email: d.Email, Name: d.Name}, nil)
		if err := invalid(append(problems, core.CheckPassword(d.Password, email)...)); err != nil {
			return nil, fmt.Errorf("%s: %w", email, err)
		}
		hash, err := m.hasher.Hash(d.Password)
		if err != nil {
			return nil, fmt.Errorf("hash: %w", err)
		}
		id, err := m.id("usr_")
		if err != nil {
			return nil, err
		}
		u := store.UserRecord{User: api.User{
			ID: id, Email: email, Name: d.Name, Status: api.StatusActive, Source: api.SourceLocal, Roles: []string{},
		}, PasswordHash: hash}
		if err := m.st.CreateUser(ctx, u, m.clock()); err != nil {
			return nil, err //nolint:wrapcheck // the store names it
		}
		ids[email] = id
	}
	return ids, nil
}

// DemoRelate writes each relationship as an administrator would, replacing
// one that exists so running the demonstration again renews an expiry.
func (m *Module) DemoRelate(ctx context.Context, tuples []api.Tuple) error {
	s, err := m.snapshot(ctx)
	if err != nil {
		return err
	}
	for _, t := range tuples {
		if err := invalid(core.CheckTuple(t, s.relations, m.clock())); err != nil {
			return fmt.Errorf("%s: %w", core.String(t), err)
		}
		t.Origin, t.CreatedBy, t.CreatedAt = api.OriginDirect, "demo", m.clock()
		if err := m.st.DeleteTuple(ctx, t); err != nil && !errors.Is(err, api.ErrNotFound) {
			return err //nolint:wrapcheck // the store names it
		}
		if err := m.st.WriteTuple(ctx, t); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
	}
	return nil
}

// DemoOwn records person as the owner of object, as an upload through the
// page would have.
func (m *Module) DemoOwn(ctx context.Context, personID, object string) error {
	return m.Own(api.WithPrincipal(ctx, api.Principal{ID: personID, Kind: api.KindUser}), object)
}
