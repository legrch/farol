package tunnel

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// nextWait bounds one wait for the next item, so that the call ends by itself.
const nextWait = 2 * time.Second

// ObserveQuery asks for the state and for what else is set: the next item of the
// queue, a health read or the poll counters of the running tunnel.
type ObserveQuery struct{ Next, Health, Polling bool }

// ObserveResult is the state with what was asked for, nil where there was none.
// Done and Report are the next item, one of them at most.
type ObserveResult struct {
	State   Snapshot
	Health  *client.TunnelHealth
	Polling *client.TunnelPolling
	Done    *Done
	Report  *client.TunnelReport
}

// Observe answers the state, with what the caller asked for.
func (s *Service) Observe(ctx context.Context, query ObserveQuery) (*ObserveResult, error) {
	owner := s.held()
	var answer ObserveResult
	if query.Next {
		next := s.queue.take(ctx, nextWait)
		answer.Done, answer.Report = next.done, next.report
	}
	if owner != nil && query.Health {
		answer.Health = owner.Health(ctx)
	}
	if owner != nil && query.Polling {
		answer.Polling = owner.Polling(ctx)
	}
	answer.State = s.snapshot(owner)
	return &answer, nil
}
