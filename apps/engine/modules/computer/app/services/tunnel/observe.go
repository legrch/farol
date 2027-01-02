package tunnel

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// ObserveTunnelCommand asks for the tunnel state. Next also removes the oldest queued item.
type ObserveTunnelCommand struct {
	Next    bool
	Health  bool
	Polling bool
}

// ObserveTunnelResult is the state with what was asked for, nil where there was none.
// Done and Report are the next item, one of them at most.
type ObserveTunnelResult struct {
	State   tunnel.Snapshot
	Health  *tunnel.Health
	Polling *tunnel.Polling
	Done    *Done
	Report  *tunnel.Report
}

// ObserveTunnel answers the state, with what the caller asked for.
func (s *Service) ObserveTunnel(ctx context.Context, cmd ObserveTunnelCommand) (*ObserveTunnelResult, error) {
	var answer ObserveTunnelResult
	if cmd.Next {
		next := s.queue.take(ctx, nextWait)
		answer.Done, answer.Report = next.done, next.report
	}
	if cmd.Health {
		answer.Health = s.deps.Tunnel.Health(ctx)
	}
	if cmd.Polling {
		answer.Polling = s.deps.Tunnel.Polling(ctx)
	}
	answer.State = s.deps.Tunnel.Snapshot()
	return &answer, nil
}

// nextWait bounds one wait for the next item, so that the call ends by itself.
const nextWait = 2 * time.Second

// take removes the oldest item, waiting at most that long for one. The zero
// item says that there was none.
func (q *queue) take(ctx context.Context, wait time.Duration) item {
	expired, stop := q.timers.Timer(wait)
	defer stop()
	for {
		q.mutex.Lock()
		if len(q.items) > 0 {
			next := q.items[0]
			q.items = q.items[1:]
			q.mutex.Unlock()
			return next
		}
		arrived := q.arrived
		q.mutex.Unlock()
		select {
		case <-arrived:
		case <-ctx.Done():
			return item{}
		case <-expired:
			return item{}
		}
	}
}
