package reservation

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// HoldChange takes the reservation for one change that its own owner makes and
// stops nothing. Nil where another holds it.
func (s *Capability) HoldChange(context.Context) func() {
	return s.Take(capabilityport.TakeParams{Holder: capabilityport.HolderChange}).Release
}
