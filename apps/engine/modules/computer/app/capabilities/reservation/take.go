package reservation

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
)

// Take takes the reservation for a change or a connector start, and nothing for
// another holder. It also protects the end of a start after Quit. Callers
// admitting new work check the desktop.
func (s *Capability) Take(holder capabilityport.Holder, command admission.Command) (func(), capabilityport.Held) {
	if s == nil || (holder != capabilityport.HolderChange && holder != capabilityport.HolderStart) {
		return nil, capabilityport.Held{}
	}
	return s.try(holder, command)
}
