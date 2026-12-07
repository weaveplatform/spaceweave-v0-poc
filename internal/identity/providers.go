package identity

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
	"github.com/weaveplatform/spaceweave/internal/identity/core"
	"github.com/weaveplatform/spaceweave/internal/identity/store"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// Providers is every single sign-on provider, by name.
func (m *Module) Providers(ctx context.Context) ([]api.Provider, error) {
	if _, err := m.must(ctx, kernel.ListProviders, kernel.IdentitySRN(kernel.ResProvider, "*")); err != nil {
		return nil, err
	}
	ps, err := m.st.Providers(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	out := make([]api.Provider, len(ps))
	for i, p := range ps {
		out[i] = p.Provider
	}
	return out, nil
}

// Provider is one provider.
func (m *Module) Provider(ctx context.Context, id string) (api.Provider, error) {
	if _, err := m.must(ctx, kernel.GetProvider, kernel.IdentitySRN(kernel.ResProvider, id)); err != nil {
		return api.Provider{}, err
	}
	p, err := m.st.Provider(ctx, id)
	return p.Provider, err //nolint:wrapcheck // the store names it
}

// checked is in normalised and checked against the other providers.
func (m *Module) checked(ctx context.Context, id string, in api.ProviderInput) (api.ProviderInput, error) {
	in = core.NormaliseProvider(in)
	roles, err := m.roles(ctx)
	if err != nil {
		return in, err
	}
	all, err := m.st.Providers(ctx)
	if err != nil {
		return in, err //nolint:wrapcheck // the store names it
	}
	others := []api.Provider{}
	for _, p := range all {
		if p.ID != id {
			others = append(others, p.Provider)
		}
	}
	return in, invalid(core.CheckProvider(in, roles, others))
}

func apply(p *store.ProviderRecord, in api.ProviderInput) {
	p.Name, p.Issuer, p.ClientID, p.Scopes, p.Claims = in.Name, in.Issuer, in.ClientID, in.Scopes, in.Claims
	p.Domains, p.CreateUsers, p.LinkByEmail = in.Domains, in.CreateUsers, in.LinkByEmail
	p.DefaultRoles, p.GroupRoles, p.Enabled = in.DefaultRoles, in.GroupRoles, in.Enabled
	p.Vendor, p.GoogleGroups = in.Vendor, in.GoogleGroups
	if in.ClientSecret != nil {
		p.ClientSecret = *in.ClientSecret
	}
	if in.DirectoryKey != nil {
		p.DirectoryKey = *in.DirectoryKey
	}
	if p.Vendor != api.VendorGoogle {
		p.DirectoryKey = ""
	}
	p.SecretSet, p.DirectoryKeySet = p.ClientSecret != "", p.DirectoryKey != ""
}

// CreateProvider adds a single sign-on provider.
func (m *Module) CreateProvider(ctx context.Context, in api.ProviderInput) (api.Provider, error) {
	_, err := m.must(ctx, kernel.CreateProvider, kernel.IdentitySRN(kernel.ResProvider, "*"))
	if err != nil {
		return api.Provider{}, err
	}
	in, err = m.checked(ctx, "", in)
	if err != nil {
		return api.Provider{}, err
	}
	p := store.ProviderRecord{Provider: api.Provider{Kind: api.ProviderOIDC, CreatedAt: m.clock(), Version: 1}}
	apply(&p, in)
	base := core.Slug(in.Name)
	p.ID = base
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		// An id is the name's slug, numbered past any taken.
		for n := 2; ; n++ {
			if _, err := m.st.Provider(ctx, p.ID); errors.Is(err, api.ErrNotFound) {
				break
			} else if err != nil {
				return err //nolint:wrapcheck // the store names it
			}
			p.ID = base + "-" + strconv.Itoa(n)
		}
		if err := m.st.CreateProvider(ctx, p); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.publish(ctx, api.EventProviderCreated.Draft(kernel.IdentitySRN(kernel.ResProvider, p.ID),
			api.ProviderEvent{Provider: p.ID}))
	})
	return p.Provider, err //nolint:wrapcheck // from the transaction's steps
}

// UpdateProvider changes a provider.
func (m *Module) UpdateProvider(ctx context.Context, id string, basedOn int, in api.ProviderInput) (api.Provider, error) {
	_, err := m.must(ctx, kernel.UpdateProvider, kernel.IdentitySRN(kernel.ResProvider, id))
	if err != nil {
		return api.Provider{}, err
	}
	in, err = m.checked(ctx, id, in)
	if err != nil {
		return api.Provider{}, err
	}
	var p store.ProviderRecord
	err = m.st.Tx(ctx, func(ctx context.Context) error {
		if p, err = m.st.Provider(ctx, id); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if p.Version != basedOn {
			return api.ErrStale
		}
		if p.Enabled && !in.Enabled {
			if err := m.keepASignIn(ctx, id); err != nil {
				return err
			}
		}
		d := api.ProviderEvent{Provider: id, Previous: &api.ProviderFields{}}
		kernel.Changed(p.Name, in.Name, &d.Name, &d.Previous.Name)
		kernel.Changed(p.Issuer, in.Issuer, &d.Issuer, &d.Previous.Issuer)
		kernel.Changed(p.Enabled, in.Enabled, &d.Enabled, &d.Previous.Enabled)
		apply(&p, in)
		if err := m.st.SaveProvider(ctx, p, basedOn); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		p.Version = basedOn + 1
		return m.publish(ctx, api.EventProviderUpdated.Draft(kernel.IdentitySRN(kernel.ResProvider, id), d))
	})
	return p.Provider, err //nolint:wrapcheck // from the transaction's steps
}

// DeleteProvider removes a provider; people who signed in through it keep
// their accounts, but can't sign in through it again.
func (m *Module) DeleteProvider(ctx context.Context, id string, basedOn int) error {
	if _, err := m.must(ctx, kernel.DeleteProvider, kernel.IdentitySRN(kernel.ResProvider, id)); err != nil {
		return err
	}
	return m.st.Tx(ctx, func(ctx context.Context) error { //nolint:wrapcheck // from the transaction's steps
		if err := m.keepASignIn(ctx, id); err != nil {
			return err
		}
		p, err := m.st.Provider(ctx, id)
		if err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		if err := m.st.DeleteProvider(ctx, id, basedOn); err != nil {
			return err //nolint:wrapcheck // the store names it
		}
		return m.publish(ctx, api.EventProviderDeleted.Draft(kernel.IdentitySRN(kernel.ResProvider, id),
			api.ProviderEvent{Provider: id, ProviderFields: api.ProviderFields{Name: &p.Name}}))
	})
}

// keepASignIn refuses to take away provider id when it is the only way
// left for anyone but administrators to sign in.
func (m *Module) keepASignIn(ctx context.Context, id string) error {
	set, err := m.settings(ctx)
	if err != nil || set.LocalSignIn {
		return err
	}
	ps, err := m.st.Providers(ctx)
	if err != nil {
		return err //nolint:wrapcheck // the store names it
	}
	if !slices.ContainsFunc(ps, func(p store.ProviderRecord) bool { return p.Enabled && p.ID != id }) {
		return &api.ConflictError{
			Kind:   api.ErrConflict,
			Detail: "password sign-in is off, so this is the only way people can sign in; turn password sign-in on first",
		}
	}
	return nil
}

// CheckProvider reads a provider's discovery document, so an
// administrator learns of a wrong issuer before anyone tries to sign in.
func (m *Module) CheckProvider(ctx context.Context, id string) (api.ProviderCheck, error) {
	if _, err := m.must(ctx, kernel.CheckProvider, kernel.IdentitySRN(kernel.ResProvider, id)); err != nil {
		return api.ProviderCheck{}, err
	}
	p, err := m.st.Provider(ctx, id)
	if err != nil {
		return api.ProviderCheck{}, err //nolint:wrapcheck // the store names it
	}
	out := api.ProviderCheck{OK: true, Issuer: p.Issuer, Problems: []string{}}
	if m.oidc == nil {
		out.OK, out.Problems = false, []string{"this server can't reach single sign-on providers"}
		return out, nil
	}
	if err := m.oidc.Discover(ctx, p.Issuer); err != nil {
		out.OK, out.Problems = false, []string{err.Error()}
	}
	if p.Vendor == api.VendorGoogle && p.GoogleGroups {
		switch m.dir {
		case nil:
			out.OK, out.Problems = false, append(out.Problems, "this server can't reach Google's directory")
		default:
			if err := m.dir.Check(ctx, p.DirectoryKey); err != nil {
				out.OK, out.Problems = false, append(out.Problems, "Google groups: "+err.Error())
			}
		}
	}
	return out, nil
}

// providersUsing names the providers that grant role.
func (m *Module) providersUsing(ctx context.Context, role string) ([]string, error) {
	ps, err := m.st.Providers(ctx)
	if err != nil {
		return nil, err //nolint:wrapcheck // the store names it
	}
	var names []string
	for _, p := range ps {
		if slices.Contains(p.DefaultRoles, role) ||
			slices.ContainsFunc(p.GroupRoles, func(g api.GroupRole) bool { return g.Role == role }) {
			names = append(names, p.Name)
		}
	}
	return names, nil
}
