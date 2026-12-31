package lifecycle

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Observe reads and changes nothing.
func (s *Capability) Observe(context.Context) (capability.LaunchState, error) {
	// Taken before the marker is read, so that no Stop falls between.
	s.turn <- struct{}{}
	raised := s.stopped
	<-s.turn
	stopping, err := s.files.Marker(domain.Stopping)
	if err != nil {
		return capability.LaunchState{}, domain.Refused(err)
	}
	var result capability.LaunchState
	s.with(func(state *domain.State) {
		result = s.proof(state)
		result.Unconfirmed = state.Unconfirmed(stopping)
		result.Interrupted = s.interrupted
	})
	result.Stopping, result.Raised = stopping, raised
	return result, nil
}
