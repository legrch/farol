package tunnel

import "github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

// Snapshot is one state of the tunnel. Of two the higher Revision is the later
// one, and Stops counts the Stops received before it.
type Snapshot struct {
	tunnel.State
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
		state.State = owner.State()
	}
	return state
}
