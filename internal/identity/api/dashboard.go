package api

import (
	"context"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// DashboardDirectory contains only the readable identities the caller manages.
type DashboardDirectory interface {
	DashboardEntries(context.Context, kernel.ResourceType) (DashboardEntries, error)
}

type DashboardEntry struct {
	ID     string
	Name   string
	Status Status
}

type DashboardEntries struct {
	Rows     []DashboardEntry
	Eligible bool
	// Unavailable is a data-read failure after collection grants established
	// eligibility. An error return means eligibility could not be decided.
	Unavailable error
}
