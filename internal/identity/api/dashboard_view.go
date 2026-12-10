package api

import "context"

// DashboardViews stores a layout for the actual signed-in person and this
// installation. A nil layout records a reset without losing the version.
type DashboardViews interface {
	DashboardView(context.Context) (int, []byte, error)
	SaveDashboardView(context.Context, int, []byte) (int, error)
}
