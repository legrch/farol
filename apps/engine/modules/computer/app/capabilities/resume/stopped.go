package resume

import connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

// Stopped ends one Stop and looks again, as after any command. An owner's Stop
// that the settings did not take holds every start from here on.
func (s *Capability) Stopped(record connector.StopRecord) {
	s.mu.lock()
	s.stopping = max(s.stopping-1, 0)
	if record != 0 {
		s.endedBy = byOwner
	}
	if record == connector.StopSaved || record == connector.StopUnsaved {
		s.unsaved = record == connector.StopUnsaved
	}
	s.mu.unlock()
	s.observe()
}
