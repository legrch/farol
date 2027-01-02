package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// Settle answers settleTurn as a neighbour keeps it.
func (s *Capability) Settle(ctx context.Context) connector.Recorded {
	return s.settleTurn(ctx).recorded()
}

// settleTurn publishes the stop of a connector whose saved runtime is of unknown
// outcome. Whoever asks states that the tunnel client of that start has ended:
// nothing here can see it. A saved runtime that is not unknown is done with
// nothing written.
func (s *Capability) settleTurn(ctx context.Context) Outcome {
	defer s.enter(context.WithoutCancel(ctx))()
	if !s.readable(ctx) {
		return s.refused(codeReadFailed)
	}
	return s.settle(ctx)
}

// settle is Settle for a caller that holds the turn. The rule is fixed here, so
// no other change is written under its proof.
func (s *Capability) settle(ctx context.Context) Outcome {
	current := s.current()
	if current == nil {
		return s.refused(codeUnavailable)
	}
	if !settings.Unsettled(current) {
		return s.done()
	}
	return s.commit(ctx, writing{
		change:   settings.Recorded(connector.Settle),
		settling: true,
	})
}
