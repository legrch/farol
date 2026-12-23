package tunnel

import (
	"context"
	"sync"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// item is one finished job, one lifecycle report, or one job that waits for the
// desktop's yes.
type item struct {
	done   *wire.ComputerTunnelDone
	report *wire.ComputerTunnelReport
	admit  *string
}

// queue holds what the desktop has not taken yet, in order. It is bounded by
// its producers: one question and one result per job, and a few reports.
type queue struct {
	mutex sync.Mutex
	items []item
	// arrived is closed and replaced by each push.
	arrived chan struct{}
}

func newQueue() *queue { return &queue{arrived: make(chan struct{})} }

func (q *queue) push(next item) {
	q.mutex.Lock()
	defer q.mutex.Unlock()
	q.items = append(q.items, next)
	close(q.arrived)
	q.arrived = make(chan struct{})
}

// take removes the oldest item, waiting at most that long for one. The zero
// item says that there was none.
func (q *queue) take(ctx context.Context, wait time.Duration) item {
	limit := time.NewTimer(wait)
	defer limit.Stop()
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
		case <-limit.C:
			return item{}
		}
	}
}
