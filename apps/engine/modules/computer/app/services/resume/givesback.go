package resume

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// GivesBackCommand asks for one start of the folder flow.
type GivesBackCommand struct{}

// GivesBackResult is its answer. Refusal is empty where that start may be made.
type GivesBackResult struct{ Refusal connector.Refusal }

// GivesBack admits one start for each live connector that a change ended. It is
// used up whatever the start comes to.
func (s *Service) GivesBack(context.Context, GivesBackCommand) (*GivesBackResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	switch {
	case s.endedBy == byOwner:
		return &GivesBackResult{connector.RefusedDisconnected}, nil
	case s.closed || s.stopping > 0 || s.endedBy != byChange:
		return &GivesBackResult{connector.RefusedStart}, nil
	}
	s.endedBy = 0
	return &GivesBackResult{}, nil
}
