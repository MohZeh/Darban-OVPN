package identity

import (
	"errors"
	"fmt"
	"slices"
)

// Kind is what a program is. It never changes once the program is made.
type Kind string

const (
	// Service acts for itself, as a shop or a bot does: its scopes, its reach and the marks of the table are all it may do.
	Service Kind = "service"
	// Console does nothing for itself: persons sign in through it, and each acts by their own role, within its scopes.
	Console Kind = "console"
)

// Reach is how far a service reaches: its own users, or everything. A console has none.
type Reach string

const (
	ReachOwn Reach = "own"
	ReachAll Reach = "all"
)

// Program is a program that uses the machine interface, as the checks know it: never its key. internal/programs keeps
// them.
type Program struct {
	ID       string
	Name     string
	Kind     Kind
	Scopes   []Scope
	Reach    Reach
	Disabled bool
	Created  int64
	// MaxUsers is the most active users a service may have, 0 for no cap (internal/users compares it).
	MaxUsers int
	// Stamp changes with the program's key: a session keeps the one it was opened with (internal/auth).
	Stamp string `json:"-"`
}

// Programs finds a program by its ID: internal/programs fills it. One that is not there is ErrProgramRefused; a store
// that cannot be read is any other error.
type Programs interface {
	Find(id string) (Program, error)
	// IDs are the IDs of every program, read once.
	IDs() (map[string]bool, error)
}

// The refusals of a program. ErrProgramRefused never says which of its reasons it is.
var (
	ErrProgramRefused    = errors.New("program_refused")
	ErrProgramNotAllowed = errors.New("program_not_allowed")
)

// Allows reports whether the verb's scope is one of the program's, whatever its kind: the first question about what a
// program may do, before any person is looked up.
func (p *Program) Allows(name string) error {
	row := byName[name]
	if row == nil {
		return fmt.Errorf("%w: %q", ErrUnknownVerb, name)
	}
	if !slices.Contains(p.Scopes, row.scope) {
		return fmt.Errorf("%w: %s needs the scope %s, which the program does not have", ErrProgramNotAllowed, name, row.scope)
	}
	return nil
}

// policy is the table's answer for a program that acts for itself: never, unless the row is marked for services.
func (p *Program) policy(name string) (Access, Scope, error) {
	if err := p.Allows(name); err != nil {
		return None, "", err
	}
	row := byName[name]
	if p.Kind != Service {
		return None, "", fmt.Errorf("%w: a console does nothing for itself", ErrProgramNotAllowed)
	}
	switch {
	case row.service == markNone:
		return None, "", fmt.Errorf("%w: %s is never open to a service", ErrProgramNotAllowed, name)
	case p.Reach == ReachAll:
		return All, row.scope, nil
	case p.Reach == ReachOwn && row.service == markOwn:
		return Own, row.scope, nil
	}
	return None, "", fmt.Errorf("%w: %s needs the reach all", ErrProgramNotAllowed, name)
}

// program is the program of an ID as its store holds it now. One that is disabled is refused as one that is not there.
func (s *Store) program(id string) (*Program, error) {
	if s.Programs == nil || !ValidID(id) {
		return nil, ErrProgramRefused
	}
	p, err := s.Programs.Find(id)
	if err != nil {
		return nil, err
	}
	if p.Disabled {
		return nil, ErrProgramRefused
	}
	return &p, nil
}
