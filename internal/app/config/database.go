package config

import (
	"net/url"
	"path/filepath"
	"strings"
)

// Database is where users, sessions and other durable records are kept.
//
// URL is postgres://… for PostgreSQL, which more than one server can share,
// or sqlite:PATH for a file beside the generated site, which needs nothing
// installed but serves one server only. Empty is sqlite:<output>/.spaceweave.db;
// a dotfile, so the site never serves it.
//
// IdentityURL, when set, keeps people, sessions and tokens apart from
// everything else: the same PostgreSQL server under a login and schema of
// their own (postgres://spaceweave_identity@db/spaceweave?search_path=identity),
// which the product's login has no grants on, or another database
// entirely. Empty keeps them in URL's database.
//
// A password is refused in the file, which may be committed: set the whole
// URL in SPACEWEAVE_DATABASE_URL or SPACEWEAVE_IDENTITY_DATABASE_URL
// instead, or leave the password out and let PGPASSWORD or ~/.pgpass
// supply it.
type Database struct {
	URL         string `yaml:"url"`
	IdentityURL string `yaml:"identityUrl"`
}

// DatabaseURL is the database to open: the configured URL, or the default
// SQLite file in the output folder.
func (c Config) DatabaseURL() string {
	if c.Database.URL != "" {
		return c.Database.URL
	}
	return "sqlite:" + filepath.Join(c.Output, ".spaceweave.db")
}

// DatabaseURLFor is the database module keeps its tables in.
func (c Config) DatabaseURLFor(module string) string {
	// The outbox and the Events module's tables must be in identity's
	// database: identity's changes publish their events in the same
	// transaction, and a subscription's change likewise.
	switch module {
	case "identity", "outbox", "events":
		if c.Database.IdentityURL != "" {
			return c.Database.IdentityURL
		}
	}
	return c.DatabaseURL()
}

func (d Database) validate(bad func(string, ...any)) {
	for key, u := range map[string]string{"database.url": d.URL, "database.identityUrl": d.IdentityURL} {
		if u != "" && !strings.HasPrefix(u, "postgres://") && !strings.HasPrefix(u, "postgresql://") &&
			(!strings.HasPrefix(u, "sqlite:") || len(u) <= len("sqlite:")) {
			bad("%s must be postgres://… or sqlite:PATH", key)
		}
	}
}

// checkFile refuses a password written into the file.
func (d Database) checkFile(bad func(string, ...any)) {
	for key, u := range map[string]string{"database.url": d.URL, "database.identityUrl": d.IdentityURL} {
		if p, err := url.Parse(u); err == nil && p.User != nil {
			if _, ok := p.User.Password(); ok {
				bad("%s must not hold a password; set it in the environment, or use PGPASSWORD or ~/.pgpass", key)
			}
		}
	}
}
