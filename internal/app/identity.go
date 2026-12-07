package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/weaveplatform/spaceweave/internal/app/config"
	"github.com/weaveplatform/spaceweave/internal/identity"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/googledir"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/oidc"
	"github.com/weaveplatform/spaceweave/internal/identity/adapters/password"
	idstore "github.com/weaveplatform/spaceweave/internal/identity/store"
	"github.com/weaveplatform/spaceweave/internal/kernel"
)

// RetiredTokens are the shared credentials sign-in replaced; serve refuses
// to start with them set, rather than let someone believe they still guard
// anything.
var RetiredTokens = []string{"SPACEWEAVE_API_TOKEN", "SPACEWEAVE_OPERATOR_TOKEN"}

// ErrRetired is a retired setting still set.
var ErrRetired = errors.New("retired setting")

// errNoIdentityDB is identity's database missing from those opened: the
// schemas serve opened don't include identity's.
var errNoIdentityDB = errors.New("identity: its database was not opened")

// CheckRetired refuses the retired token variables.
func CheckRetired(getenv func(string) (string, bool)) error {
	for _, name := range RetiredTokens {
		if v, ok := getenv(name); ok && v != "" {
			return fmt.Errorf("%w: %s no longer does anything. People now sign in, and tools use a personal or "+
				"application token from the admin page (spaceweavectl --token); unset it", ErrRetired, name)
		}
	}
	return nil
}

// OpenIdentity is the Identity module over its database in dbs, publishing
// its events to events (nil for none).
func OpenIdentity(dbs *Databases, log *slog.Logger, events kernel.Publisher) (*identity.Module, error) {
	db := dbs.For("identity")
	if db == nil {
		return nil, errNoIdentityDB
	}
	m, err := identity.New(identity.Deps{
		Store: idstore.New(db), Hasher: password.New(password.Default), OIDC: oidc.New(oidc.Options{}), Log: log,
		Directory: googledir.New(googledir.Options{}), Events: events,
	})
	if err != nil {
		return nil, fmt.Errorf("identity: %w", err)
	}
	return m, nil
}

// SetupCodeFile is where the setup code is written: in the output folder,
// as a dotfile the site never serves, readable only by whoever runs the
// server, so only someone who can read the server's files can claim it.
func SetupCodeFile(c config.Config) string { return filepath.Join(c.Output, ".setup-code") }

// PrepareSetup makes the setup code while nobody has an account. With
// preset (SPACEWEAVE_SETUP_CODE) that code is used and nothing is written;
// otherwise a new one is written to SetupCodeFile, and its path, never the
// code, is logged. Once someone has set up, the file is removed. It
// returns the file's path while it holds a live code.
func PrepareSetup(ctx context.Context, m *identity.Module, c config.Config, preset string, log *slog.Logger) (string, error) {
	file := SetupCodeFile(c)
	code, err := m.SetupCode(ctx, preset)
	if err != nil {
		return "", fmt.Errorf("setup code: %w", err)
	}
	switch {
	case code == "":
		return "", removeSetupCode(file)
	case preset != "":
		log.Warn("no administrator yet: open the site and set up with the code in SPACEWEAVE_SETUP_CODE")
		return "", removeSetupCode(file)
	}
	if err := os.MkdirAll(c.Output, 0o750); err != nil {
		return "", fmt.Errorf("setup code: %w", err)
	}
	if err := os.WriteFile(file, []byte(code+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("setup code: %w", err)
	}
	log.Warn("no administrator yet: open the site and set up with the code in this file", "file", file)
	return file, nil
}

func removeSetupCode(file string) error {
	if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove setup code: %w", err)
	}
	return nil
}

// Housekeep deletes expired sessions, tokens and codes every interval, and
// the setup code's file once someone has set up, until ctx ends.
func Housekeep(ctx context.Context, m *identity.Module, c config.Config, every time.Duration, log *slog.Logger) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := m.Expire(ctx); err != nil {
			log.Warn("expiring sessions", "err", err)
		}
		if needed, err := m.SetupNeeded(ctx); err == nil && !needed {
			if err := removeSetupCode(SetupCodeFile(c)); err != nil {
				log.Warn("removing the setup code", "err", err)
			}
		}
	}
}
