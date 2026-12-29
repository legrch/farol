package lifecycle

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

type ObserveQuery struct{}

// ObserveResult is what the markers and this owner say now. Unconfirmed is a
// standing Stop that this owner has neither proven nor passed by a fresh start.
// Raised is closed by this owner's next Stop. Another owner's Stop is only its
// marker, so a reader that waits looks again as well. The revision and the proof
// are of the same moment: a Stop is never both unconfirmed and proven.
type ObserveResult struct {
	ProofResult
	Stopping, Unconfirmed, Interrupted bool
	Raised                             <-chan struct{}
}

// Observe reads and changes nothing.
func (s *Service) Observe(context.Context, ObserveQuery) (*ObserveResult, error) {
	// Taken before the marker is read, so that no Stop falls between.
	s.turn <- struct{}{}
	raised := s.stopped
	<-s.turn
	stopping, err := s.files.Marker(domain.Stopping)
	if err != nil {
		return nil, domain.Refused(err)
	}
	result := &ObserveResult{Stopping: stopping, Raised: raised}
	s.with(func(state *domain.State) {
		result.ProofResult = s.proof(state)
		result.Unconfirmed = state.Unconfirmed(stopping)
		result.Interrupted = s.interrupted
	})
	return result, nil
}
