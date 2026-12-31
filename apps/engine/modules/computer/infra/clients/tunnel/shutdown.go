//go:build unix

package tunnel

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Shutdown is the owner's own close: it tries the end however an earlier Stop
// came out.
func (s *Client) Shutdown() error {
	s.mutex.Lock()
	if !s.settleStartHeld() {
		s.mutex.Unlock()
		return errStopUnconfirmed
	}
	unresolved, current := s.uncertain != nil || s.unconfigured, s.current
	if !unresolved && current != nil {
		current.health, current.life.phase, current.life.announced = "", tunnel.Closing, -1
	}
	s.mutex.Unlock()
	if unresolved {
		return errStopUnconfirmed
	}
	if current == nil {
		return nil
	}
	if !s.end(current, s.limits.grace, s.limits.kill) {
		s.reportUnconfirmed(current)
		return errStopUnconfirmed
	}
	s.forget(current)
	return nil
}
