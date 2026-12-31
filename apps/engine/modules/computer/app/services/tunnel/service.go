// Package tunnel holds the desktop's use cases of the connector's tunnel client:
// the longer calls and the reports that come back through a queue, over the one
// owner of the client (app/capabilities/tunnel).
//
// The commands and queries read the client and probe a file. They configure,
// start and stop none: the connector's owner does, through the capability.
//
// A refused answer says that the call changed nothing. An unknown one says that
// it may have.
package tunnel

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Dependencies are the owners around the desktop's calls.
type Dependencies struct {
	Tunnel capability.TunnelOwner
	// Timers bound the wait for the next item of the queue.
	Timers client.Timers
}

// Service holds the jobs and the queue of one backend's desktop.
type Service struct {
	deps   Dependencies
	queue  *queue
	stop   context.Context
	cancel context.CancelFunc

	mutex  gate
	number uint64
	// jobs counts the longer calls under way. idle is made by a close that waits
	// for them, and closed by the last.
	jobs int
	idle chan struct{}
}

// New serves the desktop over the tunnel's owner, whose reports it queues.
func New(deps Dependencies) *Service {
	stop, cancel := context.WithCancel(context.Background())
	s := &Service{deps: deps, queue: newQueue(deps.Timers), stop: stop, cancel: cancel, mutex: make(gate, 1)}
	deps.Tunnel.Listen(s.reported)
	return s
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock() {
	g <- struct{}{}
}

func (g gate) unlock() {
	<-g
}

func (s *Service) reported(report tunnel.Report) {
	s.queue.push(item{report: &report})
}

// end is what one longer call came to.
type end string

// The ends of a longer call.
const (
	endOK      end = "ok"
	endRefused end = "refused"
	endFailed  end = "failed"
	endUnknown end = "unknown"
)

// Done is the end of one job. Probed is set only of one that ended well.
type Done struct {
	Job    uint64
	End    end
	Code   string
	Probed tunnel.Probed
}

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
