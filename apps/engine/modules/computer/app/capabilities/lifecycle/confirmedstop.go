package lifecycle

import (
	"context"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// ConfirmedStop is the owner's proof where it is of that revision's Stop. It
// only observes: it reads no marker.
func (s *Capability) ConfirmedStop(_ context.Context, seen connector.StartRevision) (capability.ConfirmedStop, bool) {
	var now capability.LaunchState
	s.with(func(state *domain.State) { now = s.proof(state) })
	if now.Proof == nil || now.Proof.Lifetime != seen.Lifetime || now.Proof.Stop != seen.Stop {
		return capability.ConfirmedStop{}, false
	}
	return capability.ConfirmedStop{LifecycleID: now.Proof.Lifetime,
		StopRevision:        strconv.Itoa(now.Proof.Stop),
		PreparationRevision: strconv.Itoa(now.Proof.Preparation)}, true
}
