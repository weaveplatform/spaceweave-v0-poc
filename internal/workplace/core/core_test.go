package core

import (
	"math"
	"regexp"
	"strings"
	"testing"

	"github.com/weaveplatform/spaceweave/internal/workplace/api"
)

func f(v float64) *float64 { return &v }

func TestUnitChecks(t *testing.T) {
	site := api.SiteInput{Name: "HQ", Timezone: "Europe/London"}
	for name, c := range map[string]struct {
		problems []string
		want     string // "" for valid; else a substring of the one problem
	}{
		"org":                 {CheckOrganisation(api.OrganisationInput{Name: "Acme", Region: "eu-west"}), ""},
		"org region":          {CheckOrganisation(api.OrganisationInput{Name: "Acme", Region: "EU West"}), "region"},
		"org no name":         {CheckOrganisation(api.OrganisationInput{}), "name is required"},
		"site":                {CheckSite(site), ""},
		"site with position":  {CheckSite(with(site, func(s *api.SiteInput) { s.Latitude, s.Longitude = f(51.5), f(-0.12) })), ""},
		"site half position":  {CheckSite(with(site, func(s *api.SiteInput) { s.Latitude = f(51.5) })), "together"},
		"site latitude":       {CheckSite(with(site, func(s *api.SiteInput) { s.Latitude, s.Longitude = f(91), f(0) })), "latitude"},
		"site longitude":      {CheckSite(with(site, func(s *api.SiteInput) { s.Latitude, s.Longitude = f(0), f(-181) })), "longitude"},
		"site NaN":            {CheckSite(with(site, func(s *api.SiteInput) { s.Latitude, s.Longitude = f(math.NaN()), f(0) })), "latitude"},
		"site no timezone":    {CheckSite(with(site, func(s *api.SiteInput) { s.Timezone = "" })), "timezone is required"},
		"site local timezone": {CheckSite(with(site, func(s *api.SiteInput) { s.Timezone = "Local" })), "not Local"},
		"site bad timezone":   {CheckSite(with(site, func(s *api.SiteInput) { s.Timezone = "Mars/Olympus" })), "not a known"},
		"site address lines":  {CheckSite(with(site, func(s *api.SiteInput) { s.Address = "1 High St\nLondon" })), "one line"},
		"site long address":   {CheckSite(with(site, func(s *api.SiteInput) { s.Address = strings.Repeat("a", MaxAddress+1) })), "at most 200"},
		"building":            {CheckBuilding(api.BuildingInput{Name: "Tower A"}), ""},
		"building spaces":     {CheckBuilding(api.BuildingInput{Name: " Tower A"}), "spaces"},
		"building bad utf8":   {CheckBuilding(api.BuildingInput{Name: "\xff"}), "UTF-8"},
		"floor":               {CheckFloor(api.FloorInput{Name: "Basement", Ordinal: -1}), ""},
		"floor ordinal":       {CheckFloor(api.FloorInput{Name: "Roof", Ordinal: MaxOrdinal + 1}), "ordinal"},
		"floor no name":       {CheckFloor(api.FloorInput{Ordinal: 1}), "name is required"},
	} {
		switch {
		case c.want == "" && len(c.problems) > 0:
			t.Errorf("%s: %v", name, c.problems)
		case c.want != "" && (len(c.problems) != 1 || !strings.Contains(c.problems[0], c.want)):
			t.Errorf("%s: want %q, got %v", name, c.want, c.problems)
		}
	}
}

func with(s api.SiteInput, fn func(*api.SiteInput)) api.SiteInput {
	fn(&s)
	return s
}

func TestUnitIDs(t *testing.T) {
	for in, want := range map[string]string{
		"Tower A":                 "tower-a",
		"  Level 1 / East wing  ": "level-1-east-wing",
		"Café":                    "caf",
		"東京":                      "place",
		strings.Repeat("ab ", 30): strings.Repeat("ab-", 13) + "a", // cut at 40
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
	id := NewID("Tower A")
	if !regexp.MustCompile(`^tower-a-[0-9a-f]{6}$`).MatchString(id) || id == NewID("Tower A") {
		t.Fatalf("NewID: %s", id)
	}
	if !Same("HQ", "hq") || Same("HQ", "HQ2") {
		t.Fatal("Same")
	}
}
