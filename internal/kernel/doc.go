// Package kernel holds the value types every module shares, so that two
// modules, and the HTTP surfaces in front of them, agree on what an error
// means or who is asking without importing each other.
//
// It holds the error kinds: ErrNotFound, ErrStale, ErrConflict,
// ErrInvalid, ErrUnavailable, ErrUnauthenticated and ErrForbidden, which
// each HTTP surface answers with one status (404, 409, 409, 422, 503, 401
// and 403) whichever module returned them. A module names its own errors
// with Mark, so they keep their words but match the kind, and lists what
// is wrong with an input in an Invalid, or why a change was refused in a
// Conflict.
//
// It holds Principal, who a request is from, with the Capability values a
// role grants and the context helpers that carry it: WithPrincipal,
// PrincipalFrom and Require. The Identity module decides who the principal
// is; every other module only asks it.
//
// It holds Slug, the readable part of an id made from a name, and Clamp,
// the page size for a requested count.
//
// # Input and output
//
// None: no network, file, environment, clock or logging.
//
// # Dependencies
//
// The standard library only, so any package may import it, module api and
// core packages included; internal/layout enforces that.
package kernel
