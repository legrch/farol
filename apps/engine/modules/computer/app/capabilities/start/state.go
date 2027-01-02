package start

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// State answers from memory. It waits for nothing that is under way. A session
// is opened before its tunnel runs and closed after it, and none comes back: one
// that stayed the same around the look at the tunnel is that tunnel's.
func (s *Capability) State() connector.Process {
	for session := s.deps.Session.Last(); ; {
		tunnel := s.deps.Tunnel.State()
		seen := connector.Process{
			Running:       tunnel.Running,
			Ended:         tunnel.Exit != nil,
			Unresolved:    s.unresolved(),
			Unrecorded:    s.unrecorded(),
			Starting:      s.starting(),
			Recovering:    s.recovering(),
			Runtime:       tunnel.RuntimeGeneration,
			Session:       session,
			KeepsStopping: s.keepsStopping(),
			Restarts:      s.restarts(),
		}
		after := s.deps.Session.Last()
		if after == session {
			return seen
		}
		session = after
	}
}
