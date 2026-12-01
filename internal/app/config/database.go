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
// A password is refused in the file, which may be committed: set the whole
// URL in SPACEWEAVE_DATABASE_URL instead, or leave the password out and let
// PGPASSWORD or ~/.pgpass supply it.
type Database struct {
	URL string `yaml:"url"`
}

// DatabaseURL is the database to open: the configured URL, or the default
// SQLite file in the output folder.
func (c Config) DatabaseURL() string {
	if c.Database.URL != "" {
		return c.Database.URL
	}
	return "sqlite:" + filepath.Join(c.Output, ".spaceweave.db")
}

func (d Database) validate(bad func(string, ...any)) {
	u := d.URL
	if u != "" && !strings.HasPrefix(u, "postgres://") && !strings.HasPrefix(u, "postgresql://") &&
		(!strings.HasPrefix(u, "sqlite:") || len(u) <= len("sqlite:")) {
		bad("database.url must be postgres://… or sqlite:PATH")
	}
}

// checkFile refuses a password written into the file.
func (d Database) checkFile(bad func(string, ...any)) {
	if p, err := url.Parse(d.URL); err == nil && p.User != nil {
		if _, ok := p.User.Password(); ok {
			bad("database.url must not hold a password; set SPACEWEAVE_DATABASE_URL, or use PGPASSWORD or ~/.pgpass")
		}
	}
}
