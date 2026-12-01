package config

import (
	"errors"
	"strings"
	"testing"
)

func TestUnitOrganisation(t *testing.T) {
	c := Default()
	if got := c.OrganisationInput(); got.Name != "Spaceweave" || got.Region != "" {
		t.Fatalf("%+v", got)
	}
	c.Branding.Name = "Acme Spaces"
	if got := c.OrganisationInput(); got.Name != "Acme Spaces" {
		t.Fatalf("defaults to the brand's name: %+v", got)
	}
	c, err := Load(write(t, "organisation: {name: Acme Ltd, region: eu-west}\n"), true, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if got := c.OrganisationInput(); got.Name != "Acme Ltd" || got.Region != "eu-west" {
		t.Fatalf("%+v", got)
	}
	_, err = Load(write(t, "organisation: {region: EU West}\n"), true, env(nil))
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "organisation: region") {
		t.Fatalf("%v", err)
	}
}
