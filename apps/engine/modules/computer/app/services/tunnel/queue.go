package tunnel

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// item is one finished job or one lifecycle report.
type item struct {
	done   *Done
	report *tunnel.Report
}

// queue holds what the desktop has not taken yet, in order. It is bounded by
// its producers: one result per job, and a few reports.
type queue struct {
	timers client.Timers
	mutex  gate
	items  []item
	// arrived is closed and replaced by each push.
	arrived chan struct{}
}

func newQueue(timers client.Timers) *queue {
	return &queue{timers: timers, mutex: make(gate, 1), arrived: make(chan struct{})}
}

func (q *queue) push(next item) {
	q.mutex.lock()
	defer q.mutex.unlock()
	q.items = append(q.items, next)
	close(q.arrived)
	q.arrived = make(chan struct{})
}

// take removes the oldest item, waiting at most that long for one. The zero
// item says that there was none.
func (q *queue) take(ctx context.Context, wait time.Duration) item {
	expired, stop := q.timers.Timer(wait)
	defer stop()
	for {
		q.mutex.lock()
		if len(q.items) > 0 {
			next := q.items[0]
			q.items = q.items[1:]
			q.mutex.unlock()
			return next
		}
		arrived := q.arrived
		q.mutex.unlock()
		select {
		case <-arrived:
		case <-ctx.Done():
			return item{}
		case <-expired:
			return item{}
		}
	}
}
