package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Snapshot is one state of the tunnel. Of two the higher Revision is the later
// one, and Stops counts the Stops received before it.
type Snapshot struct {
	client.TunnelState
	Stops, Revision uint64
}

// snapshot is the state of the owner there is now. A caller that waited may not
// bring the one it saw before: its older state would get the newer number.
func (s *Service) snapshot() Snapshot {
	s.snapshots.lock()
	defer s.snapshots.unlock()
	s.revision++
	// The count first: a state read after a Stop must not carry an older one.
	s.mutex.lock()
	state, owner := Snapshot{Stops: s.stops, Revision: s.revision}, s.owner
	s.mutex.unlock()
	if owner != nil {
		state.TunnelState = owner.State()
	}
	return state
}

// StateQuery asks for the observation of the one owner.
type StateQuery struct{}

// StateResult is that observation.
type StateResult struct{ State client.TunnelState }

// State is the observation of the one owner, zero before one is built and where
// there is no service.
func (s *Service) State(context.Context, StateQuery) (*StateResult, error) {
	owner := s.held()
	if owner == nil {
		return &StateResult{}, nil
	}
	return &StateResult{State: owner.State()}, nil
}

// RunningQuery asks whether a client is under way.
type RunningQuery struct{}

// RunningResult says whether one is.
type RunningResult struct{ Running bool }

// Running reports a tunnel client under way, as the folder commands ask before
// they withdraw or verify a folder. Without an owner there is none, as where no
// tunnel was joined at all.
func (s *Service) Running(context.Context, RunningQuery) (*RunningResult, error) {
	owner := s.held()
	return &RunningResult{Running: owner != nil && owner.State().Running}, nil
}
