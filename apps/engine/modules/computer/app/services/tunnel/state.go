package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// StateQuery asks for the observation of the one owner.
type StateQuery struct{}

// StateResult is that observation.
type StateResult struct{ State tunnel.State }

// State is the observation of the one owner, zero before one is built and where
// there is no service.
func (s *Service) State(context.Context, StateQuery) (*StateResult, error) {
	owner := s.held()
	if owner == nil {
		return &StateResult{}, nil
	}
	return &StateResult{State: owner.State()}, nil
}
