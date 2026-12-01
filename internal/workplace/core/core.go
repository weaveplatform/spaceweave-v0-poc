// Package core holds the Workplace module's rules: what a valid
// organisation, site, building or floor is, and how ids are made.
package core

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // the image may have no zoneinfo; a site's timezone must still check
	"unicode"
	"unicode/utf8"

	"github.com/weaveplatform/spaceweave/internal/workplace/api"
)

// Limits. They must match the contracts (api/src/*/paths-workplace.yaml)
// and js/admin/model.js.
const (
	MaxName       = 80
	MaxAddress    = 200
	MinOrdinal    = -20
	MaxOrdinal    = 200
	MaxFloorPlans = 200
)

var region = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

// CheckOrganisation lists what is wrong with an organisation.
func CheckOrganisation(in api.OrganisationInput) []string {
	p := text("name", in.Name, MaxName, true)
	if in.Region != "" && !region.MatchString(in.Region) {
		p = append(p, "region must be lowercase letters, digits and hyphens, at most 40")
	}
	return p
}

// CheckSite lists what is wrong with a site.
func CheckSite(in api.SiteInput) []string {
	p := text("name", in.Name, MaxName, true)
	p = append(p, text("address", in.Address, MaxAddress, false)...)
	switch in.Timezone {
	case "":
		p = append(p, "timezone is required (an IANA name such as Europe/London)")
	case "Local":
		p = append(p, "timezone must be an IANA name, not Local")
	default:
		if _, err := time.LoadLocation(in.Timezone); err != nil {
			p = append(p, fmt.Sprintf("timezone %q is not a known IANA timezone", in.Timezone))
		}
	}
	if (in.Latitude == nil) != (in.Longitude == nil) {
		p = append(p, "latitude and longitude are set together or not at all")
	}
	if in.Latitude != nil && !within(*in.Latitude, 90) {
		p = append(p, "latitude must be between -90 and 90")
	}
	if in.Longitude != nil && !within(*in.Longitude, 180) {
		p = append(p, "longitude must be between -180 and 180")
	}
	return p
}

// CheckBuilding lists what is wrong with a building.
func CheckBuilding(in api.BuildingInput) []string { return text("name", in.Name, MaxName, true) }

// CheckFloor lists what is wrong with a floor.
func CheckFloor(in api.FloorInput) []string {
	p := text("name", in.Name, MaxName, true)
	if in.Ordinal < MinOrdinal || in.Ordinal > MaxOrdinal {
		p = append(p, fmt.Sprintf("ordinal must be between %d and %d", MinOrdinal, MaxOrdinal))
	}
	return p
}

func within(v, limit float64) bool { return !math.IsNaN(v) && v >= -limit && v <= limit }

// text checks a single line of text: trimmed, no control characters.
func text(field, v string, limit int, required bool) []string {
	switch {
	case v == "" && required:
		return []string{field + " is required"}
	case !utf8.ValidString(v):
		return []string{field + " must be UTF-8"}
	case utf8.RuneCountInString(v) > limit:
		return []string{fmt.Sprintf("%s must be at most %d characters", field, limit)}
	case strings.TrimSpace(v) != v:
		return []string{field + " must not start or end with spaces"}
	case strings.IndexFunc(v, unicode.IsControl) >= 0:
		return []string{field + " must be one line of text"}
	}
	return nil
}

// Same says whether two names are the same to a person: siblings may not
// share one, or the picker couldn't tell them apart.
func Same(a, b string) bool { return strings.EqualFold(a, b) }

// NewID is an id for a record named name: a slug of the name, so URLs and
// logs read well, and random hex, so renaming never makes two ids clash.
func NewID(name string) string {
	var b [3]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	return Slug(name) + "-" + hex.EncodeToString(b[:])
}

// Slug is name in lowercase letters, digits and single hyphens, at most 40
// characters; "place" when nothing is left.
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 40 {
			break
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "place"
	}
	return s
}
