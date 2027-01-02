//go:build unix

package tunnel

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func (s *Client) State() tunnel.State {
	s.mutex.Lock()
	current := s.current
	state := tunnel.State{
		Running:    s.uncertain != nil,
		Unresolved: s.uncertain != nil || s.unconfigured || s.unstopped,
	}
	lost := false
	if current != nil {
		state.RuntimeGeneration, state.Exit, lost = current.generation, detached(current.exit), current.lost
	}
	s.mutex.Unlock()
	if current != nil && (!lost || !s.proven(current)) {
		state.Running = true
	}
	return state
}
