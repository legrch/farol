package reservation

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
)

// Take takes the reservation for a change or a connector start, and nothing for
// another holder. It also protects the end of a start after Quit. Callers
// admitting new work check the desktop.
func (s *Capability) Take(holder capability.Holder, command admission.Command) (func(), capability.Held) {
	if s == nil || (holder != capability.HolderChange && holder != capability.HolderStart) {
		return nil, capability.Held{}
	}
	return s.try(holder, command)
}
