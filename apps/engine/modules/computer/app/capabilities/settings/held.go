package settings

import "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"

// Measured is the last measurement of the chosen Codex, nil before the first,
// for the owner of the tasks. It is answered also in a launch that publishes
// none, and invents nothing in one without an owner of the settings.
func (s *Capability) Measured() *settings.Controls {
	if s == nil {
		return nil
	}
	return s.proven()
}
