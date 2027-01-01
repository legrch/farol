//go:build unix

package tunnel

import "github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

// What is reported about one tunnel's lifetime. A report is a fact for the
// operations log: it can change no start, stop or ownership. The phase is the
// one at the moment of the report, unless the report names the one it was seen in.

// Closing annotates the current active tunnel for a stop the desktop is about
// to make, or takes the annotation back.
func (s *Client) Closing(announce bool) {
	s.mutex.Lock()
	r := s.current
	if r == nil {
		s.mutex.Unlock()
		return
	}
	if announce {
		if r.life.phase == tunnel.Active {
			r.life.phase, r.life.announced = tunnel.Closing, len(r.life.reported)
		}
		s.mutex.Unlock()
		return
	}
	before := r.life.announced
	if before < 0 {
		s.mutex.Unlock()
		return
	}
	r.life.phase, r.life.announced = tunnel.Active, -1
	seen := len(r.life.reported) != before
	if seen {
		r.life.phase = tunnel.Closing
	}
	s.mutex.Unlock()
	if seen {
		s.reportUnconfirmed(r)
		s.phase(r, tunnel.Active)
	}
}
