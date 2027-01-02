package publication

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
)

var _ capabilityport.IntentRoot = (*Capability)(nil)

// WithCurrent holds fence then state over one inspection. The inspector
// takes neither gate and performs no IO.
func (s *Capability) WithCurrent(_ context.Context, inspect func(publication.Current) error) error {
	if s == nil {
		return errDependencies
	}
	if inspect == nil {
		return s.unavailable()
	}
	s.fence.Lock()
	defer s.fence.Unlock()
	s.state.Lock()
	defer s.state.Unlock()
	return inspect(publication.Current{
		Revision:    s.activation.Revision,
		Active:      s.activation.Active,
		Exhausted:   s.activation.Exhausted,
		Withdrawing: s.activation.Withdrawing,
		Unknown:     s.unknown,
		Known:       s.known.Clone(),
	})
}
