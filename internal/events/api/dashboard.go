package api

import (
	"context"
	"time"
)

type DashboardAudit interface {
	DashboardActivity(context.Context, DashboardQuery) (DashboardPage, error)
}

type DashboardQuery struct {
	BeforeID string
	BeforeAt time.Time
	Limit    int
}

type DashboardActivity struct {
	ID      string
	At      time.Time
	Area    string
	Summary string
}

type DashboardPage struct {
	Activity []DashboardActivity
	Count    int
	More     bool
}
