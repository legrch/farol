package reservation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// HoldChange takes the reservation for one change that its own owner makes and
// stops nothing. False where another holds it.
func (s *Capability) HoldChange(context.Context) (func(), bool) {
	release, _ := s.Take(capability.HolderChange, "")
	return release, release != nil
}
