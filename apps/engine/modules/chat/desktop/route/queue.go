package route

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

const (
	// stopWait bounds one Stop. The longest Cancel of the desktop app
	// (apps/desktop/chat/conversation.ts) is one bind of 5s, five clicks of 5s
	// with four 100ms gaps and twenty confirmations of 100ms and 5s each:
	// 5 + 25 + 0.4 + 102 = 132.4s. The remaining 17.6s are for the item to be
	// polled and its answer posted.
	stopWait = 150 * time.Second
	// pollWait is how long one next waits for an item.
	pollWait = 10 * time.Second
)

// Queue is what the turn service asks the desktop through: one polled queue with
// one consumer. It is the service's page and its host. A queued item belongs to
// a turn that has or had a slot, each at most one Stop at a time and one end, or
// is the one changed item, and an item handed out is never handed out again.
type Queue struct {
	mu    sync.Mutex
	items []wire.ChatRouteNext
	// stops are the Stops that are out, by request.
	stops   map[string]*question
	last    uint64
	arrived chan struct{}
	polling bool
	// changed: one changed item is queued.
	changed bool
	// quiet: the turns are sealed, so a poll does not wait for an item.
	quiet bool

	stopWait, pollWait time.Duration
}

// question is one Stop. handed: the desktop has taken it, so it may answer.
type question struct {
	answer chan turn.Stop
	handed bool
}

var (
	_ client.Page = (*Queue)(nil)
	_ client.Host = (*Queue)(nil)
)

// NewQueue is inert.
func NewQueue() *Queue {
	return &Queue{stops: map[string]*question{}, arrived: make(chan struct{}), stopWait: stopWait, pollWait: pollWait}
}

// add queues an item. It never blocks. The lock is held.
func (q *Queue) add(item wire.ChatRouteNext) {
	q.items = append(q.items, item)
	close(q.arrived)
	q.arrived = make(chan struct{})
}

// Stop asks the desktop to stop the page run of a turn and waits for its answer,
// for the end of ctx or for stopWait. Without an answer it is unknown, also when
// the desktop never took the item.
func (q *Queue) Stop(ctx context.Context, thread string, epoch uint64) turn.Stop {
	if ctx.Err() != nil {
		return turn.StopUnknown
	}
	out := &question{answer: make(chan turn.Stop, 1)}
	q.mu.Lock()
	q.last++
	request := decimal(q.last)
	q.stops[request] = out
	q.add(wire.ChatRouteNext{Stop: &wire.ChatRouteStop{Request: request, Thread: thread, Epoch: decimal(epoch)}})
	q.mu.Unlock()

	bound := time.NewTimer(q.stopWait)
	defer bound.Stop()
	select {
	case answer := <-out.answer:
		return answer
	case <-ctx.Done():
	case <-bound.C:
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, waiting := q.stops[request]; !waiting {
		// Answered while it gave up: the answer was taken, so it counts.
		return <-out.answer
	}
	delete(q.stops, request)
	q.items = slices.DeleteFunc(q.items, func(item wire.ChatRouteNext) bool {
		return item.Stop != nil && item.Stop.Request == request
	})
	return turn.StopUnknown
}

// Ended queues the end of a turn's host side, which needs no answer.
func (q *Queue) Ended(ending turn.Ending) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.add(wire.ChatRouteNext{Ended: &wire.ChatRouteEnded{Turn: decimal(ending.Turn), Round: decimal(ending.Round), Code: string(ending.Code)}})
}

// Changed queues that the task registry may hold a change no answer announced,
// once until it is taken.
func (q *Queue) Changed() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.changed {
		return
	}
	q.changed = true
	yes := true
	q.add(wire.ChatRouteNext{Changed: &yes})
}

// quiesce answers the poll that is out, and every later one, as soon as nothing
// is queued: a process that is about to close its pipe must not have to wait out
// a poll, and nothing more will be asked of it.
func (q *Queue) quiesce() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.quiet = true
	close(q.arrived)
	q.arrived = make(chan struct{})
}

// take hands out the oldest item, waiting for one no longer than pollWait. busy
// says that another poll is waiting.
func (q *Queue) take(ctx context.Context) (item wire.ChatRouteNext, busy bool) {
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
			if item.Stop != nil {
				q.stops[item.Stop.Request].handed = true
			}
			if item.Changed != nil {
				q.changed = false
			}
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

// reply takes the desktop's answer to a Stop it was handed. A late or second
// answer finds none and changes nothing.
func (q *Queue) reply(request string, evidence turn.Stop) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	out := q.stops[request]
	if out == nil || !out.handed {
		return false
	}
	delete(q.stops, request)
	out.answer <- evidence
	return true
}

func (t *Turns) next(ctx context.Context, _ wire.Empty) (*desktop.Outcome, error) {
	item, busy := t.queue.take(ctx)
	if busy {
		return &desktop.Outcome{Status: "refused", Code: "route_next_busy"}, nil
	}
	return answer("ChatRouteNext", item)
}

// stopped passes the desktop's answer on as evidence; the turn service decides.
func (t *Turns) stopped(_ context.Context, body wire.ChatRouteStopped) (*desktop.Outcome, error) {
	if !t.queue.reply(body.Request, turn.Stop(body.Evidence)) {
		return &desktop.Outcome{Status: "refused", Code: "route_stop_unknown"}, nil
	}
	return answer("Empty", wire.Empty{})
}
