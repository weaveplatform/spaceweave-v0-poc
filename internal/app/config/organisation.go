package config

import (
	wpapi "github.com/weaveplatform/spaceweave/internal/workplace/api"
	"github.com/weaveplatform/spaceweave/internal/workplace/core"
)

// Organisation is the organisation that owns the sites and the brand. It
// seeds the organisation operators then edit in the admin page; once they
// have, the edit wins and this is only read for a fresh output folder.
type Organisation struct {
	// Name defaults to the brand's name, else Spaceweave.
	Name   string `yaml:"name"`
	Region string `yaml:"region"`
}

// OrganisationInput is the organisation as the workplace module takes it, with the
// name defaulted.
func (c Config) OrganisationInput() wpapi.OrganisationInput {
	name := c.Organisation.Name
	if name == "" {
		name = c.Branding.Name
	}
	if name == "" {
		name = "Spaceweave"
	}
	return wpapi.OrganisationInput{Name: name, Region: c.Organisation.Region}
}

func (o Organisation) validate(bad func(string, ...any)) {
	in := wpapi.OrganisationInput{Name: o.Name, Region: o.Region}
	if in.Name == "" {
		in.Name = "x" // defaulted later; only what is set is checked here
	}
	for _, p := range core.CheckOrganisation(in) {
		bad("organisation: %s", p)
	}
}
