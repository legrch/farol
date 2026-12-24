// Package task adapts Chat's task registry port to the Task module's turn
// contract. Every call is bounded, and the calls of one thread reach the
// registry in the order they were made, also after one outlasted its bound. A
// Begin given up before its write never writes.
package task

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	contract "github.com/legrch/farol/apps/engine/modules/task/contracts/turn"
)

// bound is how long one call may take. The registry waits at most a tenth of a
// second for the promotion lease; the rest of a change is its durable writes,
// the file and its directory and, when that save is not confirmed, one read back
// and sync, behind the changes already in line. Five seconds is far above a
// healthy disk and well inside the 30s the desktop waits for an answer.
const bound = 5 * time.Second

// registry is what this adapter asks of the Task contract.
type registry interface {
	Find(context.Context, string) (string, error)
	Admit(context.Context, string, uint64) (string, error)
	Begin(context.Context, contract.Ref) error
	Launch(context.Context, contract.Ref) error
	Settle(context.Context, contract.Ref, contract.Result) error
	Cancel(context.Context, contract.Ref) (string, error)
	Cancelled(context.Context, string, uint64, contract.Result) error
}

// Tasks is Chat's registry of live tasks over the Task contract.
type Tasks struct {
	registry registry
	bound    time.Duration
	// changed is told of a write that ended after its caller had its answer.
	changed func()
	mu      sync.Mutex
	// last is closed when the latest call of a thread has returned.
	last map[string]chan struct{}
}

var _ peer.Tasks = (*Tasks)(nil)

// New adapts the contract. changed must not block.
func New(tasks registry, changed func()) *Tasks {
	return &Tasks{registry: tasks, bound: bound, changed: changed, last: map[string]chan struct{}{}}
}

// run makes call once the earlier calls of the thread have returned, and waits
// for it no longer than the bound. A call that takes longer finishes on its own.
// call says whether it may have written, and must hand over what it learns
// through channels that take it unread.
func (t *Tasks) run(thread string, call func() (wrote bool)) {
	done := make(chan struct{})
	t.mu.Lock()
	before := t.last[thread]
	t.last[thread] = done
	t.mu.Unlock()
	// Set by the call's end or the caller's giving up, whichever comes first.
	var passed atomic.Bool
	go func() {
		if before != nil {
			<-before
		}
		if wrote := call(); !passed.CompareAndSwap(false, true) && wrote {
			t.changed()
		}
		t.mu.Lock()
		if t.last[thread] == done {
			delete(t.last, thread)
		}
		t.mu.Unlock()
		close(done)
	}()
	timer := time.NewTimer(t.bound)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		passed.CompareAndSwap(false, true)
	}
}

// Wait returns once no call is running, also none that outlasted its bound, or
// with ctx's error.
func (t *Tasks) Wait(ctx context.Context) error {
	for {
		var running chan struct{}
		t.mu.Lock()
		for _, running = range t.last {
			break
		}
		t.mu.Unlock()
		if running == nil {
			return nil
		}
		select {
		case <-running:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// unreadable answers a call that did not return in time.
var unreadable = peer.TaskAnswer{Outcome: peer.TaskUnreadable}

// unwritten answers a Begin given up before its write: it now never starts.
var unwritten = peer.TaskAnswer{Outcome: peer.TaskRefused, Code: "TASK_STATE_UNAVAILABLE"}

// The one handoff of a Begin between its caller and its worker. Whoever moves it
// from waiting decides whether anything is written.
const (
	waiting int32 = iota
	writing
	abandoned
)

// begin is what one Begin and its caller share.
type begin struct {
	handoff atomic.Int32
	// named has the admission the write is for, when the thread had one; late
	// the one an admitting write made; answered the whole answer.
	named, late chan string
	answered    chan peer.TaskBegun
}

// Begin marks the thread's task running, admitting one first for a thread that
// has none. Given up before its write, it is refused and nothing is written;
// later, it is unreadable and names the admission, now or through Late.
func (t *Tasks) Begin(ctx context.Context, thread string, epoch uint64) peer.TaskBegun {
	ctx = context.WithoutCancel(ctx)
	one := &begin{named: make(chan string, 1), late: make(chan string, 1), answered: make(chan peer.TaskBegun, 1)}
	t.run(thread, func() bool { return t.write(ctx, one, thread, epoch) })
	select {
	case begun := <-one.answered:
		return begun
	default:
	}
	if one.handoff.CompareAndSwap(waiting, abandoned) {
		return peer.TaskBegun{Answer: unwritten}
	}
	select {
	case begun := <-one.answered:
		return begun
	default:
	}
	select {
	case admission := <-one.named:
		return peer.TaskBegun{Answer: unreadable, Admission: admission}
	default:
		return peer.TaskBegun{Answer: unreadable, Late: one.late}
	}
}

// write is the worker of one Begin: it reads which command the thread needs and,
// unless the caller has given up, writes it.
func (t *Tasks) write(ctx context.Context, one *begin, thread string, epoch uint64) bool {
	if one.handoff.Load() == abandoned {
		return false
	}
	admission, err := t.registry.Find(ctx, thread)
	if err != nil {
		// A read writes nothing, whatever stopped it.
		refused := answer(err)
		refused.Outcome = peer.TaskRefused
		one.answered <- peer.TaskBegun{Answer: refused}
		return false
	}
	if admission != "" {
		one.named <- admission
	}
	if !one.handoff.CompareAndSwap(waiting, writing) {
		return false
	}
	if admission == "" {
		admission, err = t.registry.Admit(ctx, thread, epoch)
		one.late <- admission
	} else {
		err = t.registry.Begin(ctx, contract.Ref{Thread: thread, Admission: admission, Epoch: epoch})
	}
	one.answered <- peer.TaskBegun{Answer: answer(err), Admission: admission}
	return true
}

// bounded answers one write of the thread.
func (t *Tasks) bounded(thread string, write func() error) peer.TaskAnswer {
	answered := make(chan peer.TaskAnswer, 1)
	t.run(thread, func() bool {
		answered <- answer(write())
		return true
	})
	select {
	case got := <-answered:
		return got
	default:
		return unreadable
	}
}

func (t *Tasks) Launch(ctx context.Context, task peer.TaskTurn) peer.TaskAnswer {
	ctx = context.WithoutCancel(ctx)
	return t.bounded(task.Thread, func() error { return t.registry.Launch(ctx, ref(task)) })
}

func (t *Tasks) Settle(ctx context.Context, task peer.TaskTurn, result turn.Write) peer.TaskAnswer {
	ctx = context.WithoutCancel(ctx)
	return t.bounded(task.Thread, func() error { return t.registry.Settle(ctx, ref(task), word(result)) })
}

func (t *Tasks) StartCancel(ctx context.Context, task peer.TaskTurn) peer.TaskTicket {
	ctx = context.WithoutCancel(ctx)
	answered := make(chan peer.TaskTicket, 1)
	t.run(task.Thread, func() bool {
		ticket, err := t.registry.Cancel(ctx, ref(task))
		answered <- peer.TaskTicket{Answer: answer(err), Ticket: ticket}
		// A ticket writes nothing.
		return false
	})
	select {
	case got := <-answered:
		return got
	default:
		return peer.TaskTicket{Answer: unreadable}
	}
}

func (t *Tasks) FinishCancel(ctx context.Context, cancel peer.TaskCancel) peer.TaskAnswer {
	ctx = context.WithoutCancel(ctx)
	return t.bounded(cancel.Turn.Thread, func() error {
		return t.registry.Cancelled(ctx, cancel.Ticket, cancel.Now, word(cancel.Result))
	})
}

func ref(task peer.TaskTurn) contract.Ref {
	return contract.Ref{Thread: task.Thread, Admission: task.Admission, Epoch: task.Epoch}
}

// word is the contract's result of a write. Anything but an idle or cancelled
// task is unknown.
func word(result turn.Write) contract.Result {
	switch result {
	case turn.TaskIdle:
		return contract.Completed
	case turn.TaskCancelled:
		return contract.Cancelled
	}
	return contract.Unknown
}

// answer is Refused only for a failure that says nothing was written.
func answer(err error) peer.TaskAnswer {
	if err == nil {
		return peer.TaskAnswer{Outcome: peer.TaskDone}
	}
	var failed *contract.Failure
	if !errors.As(err, &failed) {
		return unreadable
	}
	got := peer.TaskAnswer{Outcome: peer.TaskRefused, Code: turn.Code(failed.Code)}
	if failed.Unproven {
		got.Outcome = peer.TaskUnreadable
	}
	return got
}
