package tunnel

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// ObserveQuery asks for the state and for what else is set: the next item of the
// queue, a health read or the poll counters of the running tunnel.
type ObserveQuery struct{ Next, Health, Polling bool }

// ObserveResult is the state with what was asked for, nil where there was none.
// Done and Report are the next item, one of them at most.
type ObserveResult struct {
	State   tunnel.Snapshot
	Health  *tunnel.Health
	Polling *tunnel.Polling
	Done    *Done
	Report  *tunnel.Report
}

// Observe answers the state, with what the caller asked for.
func (s *Service) Observe(ctx context.Context, query ObserveQuery) (*ObserveResult, error) {
	var answer ObserveResult
	if query.Next {
		next := s.queue.take(ctx, nextWait)
		answer.Done, answer.Report = next.done, next.report
	}
	if query.Health {
		answer.Health = s.deps.Tunnel.Health(ctx)
	}
	if query.Polling {
		answer.Polling = s.deps.Tunnel.Polling(ctx)
	}
	answer.State = s.deps.Tunnel.Snapshot()
	return &answer, nil
}

// nextWait bounds one wait for the next item, so that the call ends by itself.
const nextWait = 2 * time.Second
