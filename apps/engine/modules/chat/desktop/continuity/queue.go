package continuity

// What Go asks of the desktop goes through one polled queue with one consumer:
// each ask is handed out once and answered once. An ask whose answer never
// comes is unknown to its caller.

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

const (
	// pollWait is how long one next waits for an item.
	pollWait = 10 * time.Second
	// takeWait bounds how long an ask waits to be taken by a poll.
	takeWait = 30 * time.Second
	// quickWait bounds an ask that runs no turn on a page.
	quickWait = 60 * time.Second
	// silenceWait ends every ask of a desktop that stopped polling, a turn on
	// a page too: its answer would reach nobody.
	silenceWait = 60 * time.Second
)

// An ask without an answer either never left the queue or may have run.
var errUntaken, errLost = client.ErrAskUntaken, client.ErrAskLost

type question struct {
	ask wire.ChatSessionAsk
	// blob is what the desktop reads by parts while the ask is out.
	blob []byte
	// note records what a submit says before it can leave; noting keeps one
	// note or the end of the ask at a time.
	note   func(client.PageTurn) error
	noting sync.Mutex
	ended  bool
	taken  chan struct{}
	answer chan wire.ChatSessionAnswer
}

// queue is the asks and the views waiting for the desktop.
type queue struct {
	mu      sync.Mutex
	items   []wire.ChatSessionNext
	asks    map[string]*question
	last    uint64
	arrived chan struct{}
	polling bool
	polled  time.Time // when the last poll ended
	quiet   bool
	// closed is closed once, with quiet: every waiting ask ends by it, those
	// whose caller cannot give up too.
	closed chan struct{}

	pollWait, takeWait, quickWait, silenceWait time.Duration
}

func newQueue() *queue {
	return &queue{asks: map[string]*question{}, arrived: make(chan struct{}), closed: make(chan struct{}),
		pollWait: pollWait, takeWait: takeWait, quickWait: quickWait, silenceWait: silenceWait}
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

// put asks and waits for the answer. bound is zero for a turn on a page, which
// ends with its caller only.
func (q *queue) put(ctx context.Context, out *question, bound time.Duration) (wire.ChatSessionAnswer, error) {
	var none wire.ChatSessionAnswer
	if ctx.Err() != nil {
		return none, errUntaken
	}
	out.taken, out.answer = make(chan struct{}), make(chan wire.ChatSessionAnswer, 1)
	q.mu.Lock()
	if q.quiet {
		q.mu.Unlock()
		return none, errUntaken
	}
	q.last++
	out.ask.Ask = strconv.FormatUint(q.last, 10)
	q.asks[out.ask.Ask] = out
	ask := out.ask
	q.add(wire.ChatSessionNext{Ask: &ask})
	q.mu.Unlock()

	untaken := time.NewTimer(q.takeWait)
	defer untaken.Stop()
	var over <-chan time.Time
	if bound > 0 {
		timer := time.NewTimer(bound)
		defer timer.Stop()
		over = timer.C
	}
	taken := out.taken
	silent := time.NewTimer(q.silenceWait)
	defer silent.Stop()
	for waiting := true; waiting; {
		select {
		case answer := <-out.answer:
			return answer, nil
		case <-taken:
			untaken.Stop()
			taken = nil
		case <-untaken.C:
			waiting = false
		case <-ctx.Done():
			waiting = false
		case <-q.closed:
			waiting = false
		case <-over:
			waiting = false
		case <-silent.C:
			quiet := q.silence()
			waiting = quiet < q.silenceWait
			silent.Reset(q.silenceWait - quiet)
		}
	}
	q.mu.Lock()
	_, open := q.asks[ask.Ask]
	delete(q.asks, ask.Ask)
	waiting := len(q.items)
	q.items = slices.DeleteFunc(q.items, func(item wire.ChatSessionNext) bool {
		return item.Ask != nil && item.Ask.Ask == ask.Ask
	})
	// Still queued: no poll ever carried it.
	queued := len(q.items) < waiting
	q.mu.Unlock()
	if queued {
		return none, errUntaken
	}
	if !open {
		// Answered while it gave up: the answer was taken, so it counts.
		return <-out.answer, nil
	}
	// A note under way is over before the caller goes on.
	out.noting.Lock()
	defer out.noting.Unlock()
	out.ended = true
	return none, errLost
}

// silence is how long no poll has been waiting.
func (q *queue) silence() time.Duration {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.polling || q.polled.IsZero() {
		return 0
	}
	return time.Since(q.polled)
}

// quiesce ends every wait: nothing more is asked of a process that is about to
// close its pipe.
func (q *queue) quiesce() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.quiet {
		q.quiet = true
		close(q.closed)
	}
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
	defer func() { q.polling, q.polled = false, time.Now() }()
	bound := time.NewTimer(q.pollWait)
	defer bound.Stop()
	// A poll whose transport ended takes nothing: its answer reaches nobody.
	for ctx.Err() == nil {
		if len(q.items) > 0 {
			item, q.items = q.items[0], q.items[1:]
			if item.Ask != nil {
				if out := q.asks[item.Ask.Ask]; out != nil {
					close(out.taken)
				}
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

// handed is an ask a poll has taken and nothing has answered yet. The lock is
// held. A queued ask is not one: its answer could not be to it.
func (q *queue) handed(id string) *question {
	if slices.ContainsFunc(q.items, func(item wire.ChatSessionNext) bool { return item.Ask != nil && item.Ask.Ask == id }) {
		return nil
	}
	return q.asks[id]
}

func (q *queue) open(id string) *question {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.handed(id)
}

// reply takes the desktop's answer to an ask. A late or second one finds none.
func (q *queue) reply(answer wire.ChatSessionAnswer) bool {
	out := q.open(answer.Ask)
	if out == nil {
		return false
	}
	// A note under way is over before the answer is taken.
	out.noting.Lock()
	defer out.noting.Unlock()
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.handed(answer.Ask) != out {
		return false
	}
	delete(q.asks, answer.Ask)
	out.ended = true
	out.answer <- answer
	return true
}

// noted records what a submit says. Only a nil answer lets the page go on.
func (q *queue) noted(id string, turn client.PageTurn) error {
	out := q.open(id)
	if out == nil || out.note == nil {
		return errLost
	}
	out.noting.Lock()
	defer out.noting.Unlock()
	if out.ended {
		return errLost
	}
	return out.note(turn)
}

// part is one part of what an open ask holds.
func (q *queue) part(id string, index uint32) ([]byte, bool) {
	out := q.open(id)
	if out == nil {
		return nil, false
	}
	from := int(index) * partBytes
	if from >= len(out.blob) {
		return nil, false
	}
	return out.blob[from:min(from+partBytes, len(out.blob))], true
}
