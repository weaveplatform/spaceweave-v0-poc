package kernel

import (
	"errors"
	"fmt"
	"strings"
)

// The error kinds. Each HTTP surface answers a kind with one status, so a
// module never chooses a status and two modules never disagree.
var (
	// ErrNotFound: there is no such record. 404.
	ErrNotFound = errors.New("not found")
	// ErrStale: the record changed since the caller read the version its
	// change names. 409, and the caller reloads.
	ErrStale = errors.New("changed since it was read")
	// ErrConflict: the change can't be made in the record's present state.
	// 409, with a Conflict's Detail saying why.
	ErrConflict = errors.New("conflict")
	// ErrInvalid: the input breaks a rule. 422, with an Invalid's Problems.
	ErrInvalid = errors.New("invalid")
	// ErrUnavailable: a dependency, such as the database, can't be reached
	// now. 503, and the caller tries again.
	ErrUnavailable = errors.New("unavailable")
	// ErrUnauthenticated: no credentials, or ones that don't work. 401.
	ErrUnauthenticated = errors.New("not signed in")
	// ErrForbidden: signed in, but without the capability. 403.
	ErrForbidden = errors.New("not allowed")
)

// Mark is a module's own error of a kind: its text is the module's, and
// errors.Is matches both it and kind.
func Mark(kind error, text string) error { return &marked{kind: kind, text: text} }

type marked struct {
	kind error
	text string
}

func (m *marked) Error() string        { return m.text }
func (m *marked) Is(target error) bool { return target == m.kind }

// Invalid lists every problem with an input, so a form shows them all at
// once. Kind is the module's own ErrInvalid, which names it in the text;
// errors.Is matches Kind and ErrInvalid.
type Invalid struct {
	Kind     error
	Problems []string
}

func (e *Invalid) Error() string {
	return fmt.Sprintf("%v: %s", or(e.Kind, ErrInvalid), strings.Join(e.Problems, "; "))
}

// Is matches ErrInvalid and the module's kind.
func (e *Invalid) Is(target error) bool {
	return target == ErrInvalid || e.Kind != nil && errors.Is(e.Kind, target)
}

// Conflict says why a change was refused, in words a form can show. Kind
// is the module's own conflict, such as a record still in use; errors.Is
// matches Kind and ErrConflict.
type Conflict struct {
	Kind   error
	Detail string
}

func (e *Conflict) Error() string { return fmt.Sprintf("%v: %s", or(e.Kind, ErrConflict), e.Detail) }

// Is matches ErrConflict and the module's kind.
func (e *Conflict) Is(target error) bool {
	return target == ErrConflict || e.Kind != nil && errors.Is(e.Kind, target)
}

func or(kind, fallback error) error {
	if kind == nil {
		return fallback
	}
	return kind
}
