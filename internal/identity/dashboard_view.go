package identity

import (
	"context"
	"fmt"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

func dashboardOwner(ctx context.Context) (string, error) {
	principal, ok := kernel.PrincipalFrom(ctx)
	if !ok || principal.Kind == kernel.KindAnonymous {
		return "", kernel.ErrUnauthenticated
	}
	if principal.Kind != kernel.KindUser || principal.ID == "" {
		return "", kernel.ErrForbidden
	}
	return principal.ID, nil
}

func (m *Module) DashboardView(ctx context.Context) (int, []byte, error) {
	person, err := dashboardOwner(ctx)
	if err != nil {
		return 0, nil, err
	}
	version, layout, err := m.st.DashboardView(ctx, person)
	if err != nil {
		return 0, nil, fmt.Errorf("load dashboard view: %w", err)
	}
	return version, layout, nil
}

func (m *Module) SaveDashboardView(ctx context.Context, basedOn int, layout []byte) (int, error) {
	person, err := dashboardOwner(ctx)
	if err != nil {
		return 0, err
	}
	version, err := m.st.SaveDashboardView(ctx, person, basedOn, layout)
	if err != nil {
		return 0, fmt.Errorf("save dashboard view: %w", err)
	}
	return version, nil
}
