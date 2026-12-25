package continuity

// What Go tells the desktop goes through one polled queue with one consumer:
// each item is handed out once.

import (
	"context"
	"slices"
	"sync"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// pollWait is how long one next waits for an item.
const pollWait = 10 * time.Second

// queue is the views and the results waiting for the desktop.
type queue struct {
	mu       sync.Mutex
	items    []wire.ChatSessionNext
	arrived  chan struct{}
	polling  bool
	quiet    bool
	pollWait time.Duration
}

func newQueue() *queue {
	return &queue{arrived: make(chan struct{}), pollWait: pollWait}
}

// add queues an item. It never blocks. The lock is held.
func (q *queue) add(item wire.ChatSessionNext) {
	q.items = append(q.items, item)
	close(q.arrived)
	q.arrived = make(chan struct{})
}

// show queues what a task shows now, in place of what it was about to show.
func (q *queue) show(view wire.ChatSessionView) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.items = slices.DeleteFunc(q.items, func(item wire.ChatSessionNext) bool {
		return item.View != nil && item.View.Task == view.Task
	})
	q.add(wire.ChatSessionNext{View: &view})
}

// done queues the result of a job.
func (q *queue) done(done wire.ChatSessionDone) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.add(wire.ChatSessionNext{Done: &done})
}

// quiesce ends the wait of a poll: the process is about to close its pipe.
func (q *queue) quiesce() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.quiet = true
	close(q.arrived)
	q.arrived = make(chan struct{})
}

// take hands out the oldest item, waiting for one no longer than pollWait. busy
// says that another poll is waiting.
func (q *queue) take(ctx context.Context) (item wire.ChatSessionNext, busy bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.polling {
		return item, true
	}
	q.polling = true
	defer func() { q.polling = false }()
	bound := time.NewTimer(q.pollWait)
	defer bound.Stop()
	// A poll whose transport ended takes nothing: its answer reaches nobody.
	for ctx.Err() == nil {
		if len(q.items) > 0 {
			item, q.items = q.items[0], q.items[1:]
			return item, false
		}
		if q.quiet {
			break
		}
		arrived := q.arrived
		q.mu.Unlock()
		expired := false
		select {
		case <-arrived:
		case <-ctx.Done():
		case <-bound.C:
			expired = true
		}
		q.mu.Lock()
		if expired {
			break
		}
	}
	return item, false
}
