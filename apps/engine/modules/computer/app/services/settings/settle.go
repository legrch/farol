package settings

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// SettleCommand publishes the stop of a connector whose saved runtime is of
// unknown outcome. Whoever asks states that the tunnel client of that start has
// ended: nothing here can see it.
type SettleCommand struct{}

// SettleResult is its answer.
type SettleResult struct{ Outcome }

// Settle writes that stop. A saved runtime that is not unknown is done with
// nothing written.
func (s *Service) Settle(ctx context.Context, _ SettleCommand) (*SettleResult, error) {
	s.turn.lock()
	defer s.turn.unlock()
	if !s.readable() {
		return &SettleResult{s.refused(codeReadFailed)}, nil
	}
	return &SettleResult{s.settle(ctx)}, nil
}

// settle is Settle for a caller that holds the turn. The rule is fixed here, so
// no other change is written under its proof.
func (s *Service) settle(ctx context.Context) Outcome {
	current := s.current()
	if current == nil {
		return s.refused(codeUnavailable)
	}
	if !settings.Unsettled(current) {
		return s.done()
	}
	return s.commit(ctx, writing{change: settings.Recorded(connector.Settle), settling: true})
}
