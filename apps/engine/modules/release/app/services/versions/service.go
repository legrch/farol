// Package versions holds the operations on the versions of Farol that its
// profile keeps.
package versions

import repoport "github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"

// Deps are the ports of the operations.
type Deps struct {
	Versions repoport.Versions
}

// Service is the operations over one profile.
type Service struct {
	deps Deps
}

// New returns the operations over deps.
func New(deps Deps) *Service {
	return &Service{deps: deps}
}
