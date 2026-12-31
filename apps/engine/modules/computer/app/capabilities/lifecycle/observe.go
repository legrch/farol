package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Observe reads and changes nothing.
func (s *Capability) Observe(context.Context) (capability.LaunchState, error) {
	// Taken before the marker is read, so that no Stop falls between.
	s.turn <- struct{}{}
	raised := s.stopped
	<-s.turn
	stopping, err := s.files.Marker(lifecycle.Stopping)
	if err != nil {
		return capability.LaunchState{}, lifecycle.Refused(err)
	}
	var result capability.LaunchState
	s.with(func(state *lifecycle.State) {
		result = s.proof(state)
		result.Unconfirmed = state.Unconfirmed(stopping)
		result.Interrupted = s.interrupted
	})
	result.Stopping, result.Raised = stopping, raised
	return result, nil
}
