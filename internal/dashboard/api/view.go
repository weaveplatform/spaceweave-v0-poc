package api

import "context"

// Placement persists a card's position and whether it is visible. Slice
// order determines the order within each column.
type Placement struct {
	CardID  CardID `json:"cardId"`
	Column  int    `json:"column"`
	Visible bool   `json:"visible"`
}

type Layout struct {
	Columns int         `json:"columns"`
	Cards   []Placement `json:"cards"`
}

type View struct {
	Layout
	Version int
}

type Views interface {
	View(context.Context) (View, error)
	UpdateView(context.Context, int, Layout) (View, error)
	ResetView(context.Context, int) (View, error)
}

type Dashboard interface {
	Reader
	Views
}
