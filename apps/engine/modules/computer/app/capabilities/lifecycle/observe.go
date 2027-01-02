package lifecycle

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Observe reads and changes nothing.
func (s *Capability) Observe(context.Context) (capabilityport.LaunchState, error) {
	// Taken before the marker is read, so that no Stop falls between.
	s.turn <- struct{}{}
	raised := s.stopped
	<-s.turn
	stopping, err := s.files.HasMarker(lifecycle.Stopping)
	if err != nil {
		return capabilityport.LaunchState{}, lifecycle.Refused(err)
	}
	var result capabilityport.LaunchState
	s.with(func(state *lifecycle.State) {
		result = s.proof(state)
		result.Unconfirmed = state.Unconfirmed(stopping)
		result.Interrupted = s.interrupted
	})
	result.Stopping, result.Raised = stopping, raised
	return result, nil
}
