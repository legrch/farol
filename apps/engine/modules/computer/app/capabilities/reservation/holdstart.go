package reservation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// HoldStart takes the reservation for a connector start.
func (s *Capability) HoldStart(context.Context) (func(), bool) {
	release, _ := s.Take(capability.HolderStart, "")
	return release, release != nil
}
