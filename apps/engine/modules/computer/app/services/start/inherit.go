package start

import (
	"context"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// InheritCommand hands over what the cores before this one started of a lost
// connector. Successor says that the launch's own start takes the place of one of
// theirs.
type InheritCommand struct {
	Restarts  connector.Restarts
	Successor bool
}

// InheritResult is its answer.
type InheritResult struct{}

// Inherit counts those starts with this core's own: the limit is one, whichever
// core made them. It is asked before the launch starts anything.
func (s *Service) Inherit(_ context.Context, command InheritCommand) (*InheritResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	s.supervision.Inherit(command.Restarts, s.deps.Now())
	s.succeeds = command.Successor
	return &InheritResult{}, nil
}
