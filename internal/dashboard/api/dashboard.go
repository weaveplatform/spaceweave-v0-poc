// Package api is the in-process contract for the admin dashboard.
package api

import (
	"context"
	"errors"
	"time"

	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// CardID is a stable identifier used by the API and saved layouts.
type CardID string

const (
	WorkplaceCoverage CardID = "workplaceCoverage"
	FloorPlanStatus   CardID = "floorPlanStatus"
	NeedsAttention    CardID = "needsAttention"
	PeopleAccess      CardID = "peopleAccess"
	AuditActivity     CardID = "auditActivity"
)

// BucketID identifies a count and its matching drill-down within a card.
type BucketID string

const (
	DefaultLimit = 25
	MaxLimit     = 100
)

var (
	ErrSite        = errors.New("dashboard site is unavailable")
	ErrCard        = errors.New("dashboard card is unavailable to this caller")
	ErrBucket      = errors.New("unknown dashboard bucket")
	ErrCursor      = errors.New("invalid dashboard cursor")
	ErrLimit       = errors.New("invalid dashboard page limit")
	ErrUnavailable = errors.New("dashboard data source is temporarily unavailable")
)

// Scope selects a site. An empty SiteID means all permitted sites. A provider
// for an organisation-wide card always receives an empty Scope.
type Scope struct {
	SiteID string
}

type Site struct {
	ID   string
	Name string
}

// Item contains only the fields a provider is allowed to expose.
type Item struct {
	ID         string
	Name       string
	Kind       kernel.ResourceType
	SiteID     string
	BuildingID string
	FloorID    string
	At         time.Time
	Area       string
	Summary    string
}

// Key is the position of the last visible item, independent of whether it is
// still visible on the next request. Resource pages use name and ID, while
// audit pages use time and ID.
type Key struct {
	ID   string    `json:"id"`
	Name string    `json:"name,omitempty"`
	At   time.Time `json:"at,omitzero"`
}

func (i Item) Key() Key { return Key{ID: i.ID, Name: i.Name, At: i.At} }

// Window requests a page or, with zero limit, just a count.
type Window struct {
	After Key
	Limit int
}

type Selection struct {
	Count int
	Items []Item
	More  bool
}

// Query applies the same resource filtering to a bucket's count and page.
// Count is independent of the window. More reports additional visible items.
type Query func(context.Context, Window) (Selection, error)

type BucketSource struct {
	ID           BucketID
	PreviewLimit int
	// Open checks current bucket eligibility before a cursor is interpreted.
	// A zero Opened means denied. Errors mean eligibility could not be decided.
	Open func(context.Context, Scope) (Opened, error)
}

type Opened struct {
	Query Query
}

type CardSource struct {
	ID               CardID
	OrganisationWide bool
	Buckets          []BucketSource
}

// SiteSource returns only the sites the caller may choose for site-based cards.
type SiteSource func(context.Context) ([]Site, error)

type Bucket struct {
	ID    BucketID
	Count int
	Items []Item
}

type Card struct {
	ID               CardID
	OrganisationWide bool
	Unavailable      bool
	Buckets          []Bucket
}

type Snapshot struct {
	AsOf  time.Time
	Scope Scope
	Sites []Site
	Cards []Card
}

type PageRequest struct {
	Scope  Scope
	Card   CardID
	Bucket BucketID
	Limit  int
	Cursor string
}

type Page struct {
	Items      []Item
	NextCursor string
}

type Reader interface {
	Snapshot(context.Context, Scope) (Snapshot, error)
	Items(context.Context, PageRequest) (Page, error)
}
