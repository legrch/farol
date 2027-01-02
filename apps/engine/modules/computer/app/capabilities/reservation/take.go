package reservation

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Take takes the reservation for a change or a connector start, and nothing for
// another holder. It also protects the end of a start after Quit. Callers
// admitting new work check the desktop.
func (s *Capability) Take(params capabilityport.TakeParams) *capabilityport.TakeResult {
	holder := params.Holder
	if s == nil || (holder != capabilityport.HolderChange && holder != capabilityport.HolderStart) {
		return &capabilityport.TakeResult{}
	}
	release, held := s.try(holder, params.Command)
	return &capabilityport.TakeResult{
		Release: release,
		Held:    held,
	}
}
