// Package task adapts Chat's task registry port to the Task module's turn
// contract. Every call is bounded, and the calls of one thread reach the
// registry in the order they were made, also after one outlasted its bound.
package task

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/legrch/farol/modules/chat/app/ports/peer"
	"github.com/legrch/farol/modules/chat/domain/turn"
	contract "github.com/legrch/farol/modules/task/contracts/turn"
)

// bound is how long one call may take. The registry waits at most 15ms for the
// promotion lease; the rest of a change is its durable writes, the file and its
// directory and, when that save is not confirmed, one read back and sync, behind
// the changes already in line. Five seconds is far above a healthy disk and well
// inside the 30s the desktop waits for an answer.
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
	mu       sync.Mutex
	// last is closed when the latest call of a thread has returned.
	last map[string]chan struct{}
}

var _ peer.Tasks = (*Tasks)(nil)

// New adapts the contract.
func New(tasks registry) *Tasks {
	return &Tasks{registry: tasks, bound: bound, last: map[string]chan struct{}{}}
}

// run makes call once the earlier calls of the thread have returned, and waits
// for it no longer than the bound. A call that takes longer finishes on its own.
// call must hand over what it learns through a channel that takes it unread.
func (t *Tasks) run(thread string, call func()) {
	done := make(chan struct{})
	t.mu.Lock()
	before := t.last[thread]
	t.last[thread] = done
	t.mu.Unlock()
	go func() {
		if before != nil {
			<-before
		}
		call()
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
	}
}

// unreadable answers a call that did not return in time.
var unreadable = peer.TaskAnswer{Outcome: peer.TaskUnreadable}

// Begin marks the thread's task running, admitting one first for a thread that
// has none. The admission is named whenever it was known before the write.
func (t *Tasks) Begin(ctx context.Context, thread string, epoch uint64) peer.TaskBegun {
	ctx = context.WithoutCancel(ctx)
	named, answered := make(chan string, 1), make(chan peer.TaskBegun, 1)
	t.run(thread, func() { answered <- t.begin(ctx, thread, epoch, named) })
	select {
	case begun := <-answered:
		return begun
	default:
	}
	late := peer.TaskBegun{Answer: unreadable}
	select {
	case late.Admission = <-named:
	default:
	}
	return late
}

func (t *Tasks) begin(ctx context.Context, thread string, epoch uint64, named chan<- string) peer.TaskBegun {
	admission, err := t.registry.Find(ctx, thread)
	if err != nil {
		// A read writes nothing, whatever stopped it.
		refused := answer(err)
		refused.Outcome = peer.TaskRefused
		return peer.TaskBegun{Answer: refused}
	}
	if admission == "" {
		admission, err = t.registry.Admit(ctx, thread, epoch)
		return peer.TaskBegun{Answer: answer(err), Admission: admission}
	}
	named <- admission
	err = t.registry.Begin(ctx, contract.Ref{Thread: thread, Admission: admission, Epoch: epoch})
	return peer.TaskBegun{Answer: answer(err), Admission: admission}
}

// bounded answers one write of the thread.
func (t *Tasks) bounded(thread string, write func() error) peer.TaskAnswer {
	answered := make(chan peer.TaskAnswer, 1)
	t.run(thread, func() { answered <- answer(write()) })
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
	t.run(task.Thread, func() {
		ticket, err := t.registry.Cancel(ctx, ref(task))
		answered <- peer.TaskTicket{Answer: answer(err), Ticket: ticket}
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
