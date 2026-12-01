package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/weaveplatform/spaceweave/internal/identity/api"
)

// ProviderRecord is a provider as stored, with its secrets.
type ProviderRecord struct {
	api.Provider
	ClientSecret string
	// DirectoryKey is the Google service account key groups are read
	// with, or empty.
	DirectoryKey string
}

// providerConfig is what the config column holds: everything about a
// provider that isn't a column of its own.
type providerConfig struct {
	Vendor       api.Vendor      `json:"vendor"`
	Issuer       string          `json:"issuer"`
	ClientID     string          `json:"clientId"`
	Scopes       []string        `json:"scopes"`
	Claims       api.Claims      `json:"claims"`
	Domains      []string        `json:"domains"`
	CreateUsers  bool            `json:"createUsers"`
	LinkByEmail  bool            `json:"linkByEmail"`
	DefaultRoles []string        `json:"defaultRoles"`
	GroupRoles   []api.GroupRole `json:"groupRoles"`
	GoogleGroups bool            `json:"googleGroups,omitempty"`
}

const providerColumns = "id, kind, name, enabled, config, client_secret, directory_key, created_at, version"

func scanProvider(row interface{ Scan(...any) error }) (ProviderRecord, error) {
	var (
		p       ProviderRecord
		enabled int
		config  string
		created int64
	)
	if err := row.Scan(&p.ID, &p.Kind, &p.Name, &enabled, &config, &p.ClientSecret, &p.DirectoryKey, &created, &p.Version); err != nil {
		return p, err //nolint:wrapcheck // wrapped by the caller
	}
	var c providerConfig
	if err := json.Unmarshal([]byte(config), &c); err != nil {
		return p, fmt.Errorf("provider %s's settings: %w", p.ID, err)
	}
	p.Enabled, p.SecretSet, p.DirectoryKeySet = enabled == 1, p.ClientSecret != "", p.DirectoryKey != ""
	// A provider stored before vendors were recorded is a plain one.
	p.Vendor, p.GoogleGroups = c.Vendor, c.GoogleGroups
	if p.Vendor == "" {
		p.Vendor = api.VendorOIDC
	}
	p.CreatedAt = time.UnixMilli(created).UTC()
	p.Issuer, p.ClientID, p.Scopes, p.Claims = c.Issuer, c.ClientID, nonNil(c.Scopes), c.Claims
	p.Domains, p.CreateUsers, p.LinkByEmail = nonNil(c.Domains), c.CreateUsers, c.LinkByEmail
	p.DefaultRoles, p.GroupRoles = nonNil(c.DefaultRoles), c.GroupRoles
	if p.GroupRoles == nil {
		p.GroupRoles = []api.GroupRole{}
	}
	return p, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func configOf(p api.Provider) (string, error) {
	b, err := json.Marshal(providerConfig{
		Vendor: p.Vendor, GoogleGroups: p.GoogleGroups, Issuer: p.Issuer, ClientID: p.ClientID, Scopes: p.Scopes, Claims: p.Claims, Domains: p.Domains,
		CreateUsers: p.CreateUsers, LinkByEmail: p.LinkByEmail, DefaultRoles: p.DefaultRoles, GroupRoles: p.GroupRoles,
	})
	if err != nil {
		return "", fmt.Errorf("provider settings: %w", err)
	}
	return string(b), nil
}

// Providers is every provider, by name.
func (s *Store) Providers(ctx context.Context) ([]ProviderRecord, error) {
	rows, err := s.db.Query(ctx, "SELECT "+providerColumns+" FROM identity_providers ORDER BY name_key")
	if err != nil {
		return nil, wrap("list providers", err)
	}
	defer func() { _ = rows.Close() }()
	out := []ProviderRecord{}
	for rows.Next() {
		p, err := scanProvider(rows)
		if err != nil {
			return nil, wrap("list providers", err)
		}
		out = append(out, p)
	}
	return out, wrap("list providers", rows.Err())
}

// Provider is one provider.
func (s *Store) Provider(ctx context.Context, id string) (ProviderRecord, error) {
	p, err := scanProvider(s.db.QueryRow(ctx, "SELECT "+providerColumns+" FROM identity_providers WHERE id = ?", id))
	return p, wrap("read provider", err)
}

// CreateProvider stores a new provider at version 1.
func (s *Store) CreateProvider(ctx context.Context, p ProviderRecord) error {
	config, err := configOf(p.Provider)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, "INSERT INTO identity_providers ("+providerColumns+", name_key) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1, ?)",
		p.ID, p.Kind, p.Name, flag(p.Enabled), config, p.ClientSecret, p.DirectoryKey, ms(p.CreatedAt), strings.ToLower(p.Name))
	return wrap("create provider", err)
}

// SaveProvider changes a provider if it is still at basedOn.
func (s *Store) SaveProvider(ctx context.Context, p ProviderRecord, basedOn int) error {
	config, err := configOf(p.Provider)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(ctx, "UPDATE identity_providers SET name = ?, name_key = ?, enabled = ?, config = ?, "+
		"client_secret = ?, directory_key = ?, version = version + 1 WHERE id = ? AND version = ?",
		p.Name, strings.ToLower(p.Name), flag(p.Enabled), config, p.ClientSecret, p.DirectoryKey, p.ID, basedOn)
	return s.versioned(res, err, "save provider")
}

// DeleteProvider removes a provider, if it is still at basedOn; its links
// go with it, by their foreign key.
func (s *Store) DeleteProvider(ctx context.Context, id string, basedOn int) error {
	res, err := s.db.Exec(ctx, "DELETE FROM identity_providers WHERE id = ? AND version = ?", id, basedOn)
	return s.versioned(res, err, "delete provider")
}

// LinkedUser is the person a provider's subject signs in as.
func (s *Store) LinkedUser(ctx context.Context, providerID, subject string) (string, error) {
	var id string
	err := s.db.QueryRow(ctx, "SELECT user_id FROM identity_links WHERE provider_id = ? AND subject = ?",
		providerID, subject).Scan(&id)
	return id, wrap("read link", err)
}

// Link records that a provider's subject signs in as a person.
func (s *Store) Link(ctx context.Context, providerID, subject, userID string, now time.Time) error {
	_, err := s.db.Exec(ctx, "INSERT INTO identity_links (provider_id, subject, user_id, created_at) VALUES (?, ?, ?, ?)",
		providerID, subject, userID, ms(now))
	return wrap("link", err)
}

// LinkedTo is whether a person is linked to some subject of a provider.
func (s *Store) LinkedTo(ctx context.Context, providerID, userID string) (bool, error) {
	var n int
	err := s.db.QueryRow(ctx, "SELECT count(*) FROM identity_links WHERE provider_id = ? AND user_id = ?",
		providerID, userID).Scan(&n)
	return n > 0, wrap("read link", err)
}

// AttemptRecord is a sign-in begun at a provider.
type AttemptRecord struct {
	Digest, ProviderID, State, Nonce, Verifier, Redirect, Next string
	CreatedAt                                                  time.Time
}

// CreateAttempt stores a sign-in begun at a provider.
func (s *Store) CreateAttempt(ctx context.Context, a AttemptRecord) error {
	_, err := s.db.Exec(ctx, "INSERT INTO identity_sso_attempts (digest, provider_id, state, nonce, verifier, "+
		"redirect, next, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		a.Digest, a.ProviderID, a.State, a.Nonce, a.Verifier, a.Redirect, a.Next, ms(a.CreatedAt))
	return wrap("start sign-in", err)
}

// TakeAttempt reads and deletes the attempt digest names, so it is used
// once: a second callback with the same cookie finds nothing.
func (s *Store) TakeAttempt(ctx context.Context, digest string) (AttemptRecord, error) {
	a := AttemptRecord{Digest: digest}
	var created int64
	err := s.db.QueryRow(ctx, "DELETE FROM identity_sso_attempts WHERE digest = ? "+
		"RETURNING provider_id, state, nonce, verifier, redirect, next, created_at", digest).
		Scan(&a.ProviderID, &a.State, &a.Nonce, &a.Verifier, &a.Redirect, &a.Next, &created)
	a.CreatedAt = time.UnixMilli(created).UTC()
	return a, wrap("finish sign-in", err)
}
