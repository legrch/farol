package lifecycle

import (
	"context"
	"strconv"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// ConfirmedStop is the owner's proof where it is of that revision's Stop. It
// only observes: it reads no marker.
func (s *Capability) ConfirmedStop(_ context.Context, seen connector.StartRevision) (capabilityport.ConfirmedStop, bool) {
	var now capabilityport.LaunchState
	s.with(func(state *lifecycle.State) { now = s.proof(state) })
	if now.Proof == nil || now.Proof.Lifetime != seen.Lifetime || now.Proof.Stop != seen.Stop {
		return capabilityport.ConfirmedStop{}, false
	}
	return capabilityport.ConfirmedStop{LifecycleID: now.Proof.Lifetime,
		StopRevision:        strconv.Itoa(now.Proof.Stop),
		PreparationRevision: strconv.Itoa(now.Proof.Preparation)}, true
}
