package handoff

// The run of the handoff in one engine: the rights of its launch, the calls under
// way over every slot of it and from the owner, and the end of the lifetime that
// serves them.

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const (
	// retireBudget is all that the end of the handoff takes. The run has two
	// seconds before it to shut the selected read and two after it to close the
	// read, and the desktop gives the whole of a retirement 16 s.
	retireBudget = 9 * time.Second
	// changeBudget is how long of that a change under way is waited for.
	changeBudget = 5 * time.Second
)

// tasks is one lifetime for the participants of its connectors.
type tasks func(capability.HandoffCaller) calls

// calls are the operations for one of those participants.
type calls interface {
	Catalogue(context.Context, CatalogueQuery) (*CatalogueResult, error)
	List(context.Context, ListQuery) (*ListResult, error)
	Status(context.Context, StatusQuery) (*StatusResult, error)
	Result(context.Context, ResultQuery) (*ResultResult, error)
	Operation(context.Context, OperationQuery) (*OperationResult, error)
	Create(context.Context, CreateCommand) (*CreateResult, error)
	Message(context.Context, MessageCommand) (*MessageResult, error)
	Continue(context.Context, ContinueCommand) (*ContinueResult, error)
	Stop(context.Context, StopCommand) (*StopResult, error)
}

// ownedTasks are the operations of one lifetime for its owner.
type ownedTasks interface {
	List(context.Context) ([]OwnedRow, error)
	Stop(context.Context, OwnerStop) (*StopResult, error)
}

// Rights are what the owner turned on. The zero value is off.
type Rights struct{ See, Control bool }

// RunDependencies are what one engine run composes the handoff from.
type RunDependencies struct {
	Rights Rights
	Grants capability.HandoffGrants
	// Open opens the lifetime on the first call and answers its ports.
	Open func() (Dependencies, error)
	// Ways are for the owner's own operations over the same lifetime, nil without
	// them.
	Ways   capability.HandoffOwners
	Budget capability.Budget
	Clock  clientport.Clock
	// WithDeadline is context.WithDeadline, injected because this layer may not
	// reach it.
	WithDeadline func(context.Context, time.Time) (context.Context, context.CancelFunc)
	// Retire ends the lifetime that was opened, if one was, and then asks join
	// whether every call has returned.
	Retire func(ctx context.Context, join func(context.Context) bool) error
}

// Run serves the handoff calls of one engine run. A nil one serves nothing and
// ends nothing.
type Run struct {
	rights Rights
	grants capability.HandoffGrants
	tasks  func() (tasks, error)
	owned  func() (ownedTasks, error)
	budget capability.Budget
	clock  clientport.Clock
	within func(context.Context, time.Time) (context.Context, context.CancelFunc)
	retire func(context.Context, func(context.Context) bool) error

	total, patience time.Duration

	// mu guards the calls under way.
	mu     gate
	closed bool
	// ownerCalled says that an owner's call was taken.
	ownerCalled bool
	// calls are all under way, changes those of them that may change something.
	calls, changes underWay

	settling once
	settled  bool          // every change ended within its wait
	left     time.Duration // what the wait left of total

	ending once
	told   error // what the one end of the handoff told
}

// NewRun is nil without the right to see and without the owner's operations.
func NewRun(d RunDependencies) *Run {
	if !d.Rights.See && d.Ways == nil || d.Grants == nil || d.Open == nil || d.Budget == nil || d.Clock == nil || d.WithDeadline == nil || d.Retire == nil {
		return nil
	}
	r := &Run{rights: d.Rights, grants: d.Grants, budget: d.Budget, clock: d.Clock, within: d.WithDeadline, retire: d.Retire,
		total: retireBudget, patience: changeBudget, mu: make(gate, 1), settling: once{gate: make(gate, 1)}, ending: once{gate: make(gate, 1)}}
	r.tasks = opened(func() (tasks, error) {
		parts, err := d.Open()
		if err != nil {
			return nil, err
		}
		// New refuses a lifetime that is not there, which patient would hide.
		if parts.Lifetime != nil {
			parts.Lifetime = patient{parts.Lifetime, d.Budget}
		}
		s, err := New(parts)
		if err != nil {
			return nil, err
		}
		return func(caller capability.HandoffCaller) calls { return For(s, caller) }, nil
	})
	if d.Ways != nil {
		r.owned = opened(func() (ownedTasks, error) {
			parts, err := d.Open()
			if err != nil {
				return nil, err
			}
			return newOwner(parts, d.Ways)
		})
	}
	return r
}

// Serves reports that the launch turned the handoff on: the owner's own
// operations alone are not that.
func (r *Run) Serves() bool { return r != nil && r.rights != (Rights{}) }

// enter counts a call in, unless the end of the handoff began.
func (r *Run) enter(effect, owner bool) bool {
	r.mu.lock()
	defer r.mu.unlock()
	if r.closed {
		return false
	}
	r.ownerCalled = r.ownerCalled || owner
	r.calls.add()
	if effect {
		r.changes.add()
	}
	return true
}

func (r *Run) leave(effect bool) {
	r.mu.lock()
	defer r.mu.unlock()
	if effect {
		r.changes.done()
	}
	r.calls.done()
}

// failed is why an opening gives a call nothing to run on, nil where it does.
func failed(err error, missing bool) error {
	switch {
	case task.Unproved(err):
		// The journal may hold the change this call repeats.
		return task.ErrUnknown
	case err != nil || missing:
		return task.ErrUnavailable
	}
	return nil
}

// bounded keeps a change inside the deadline its caller fixed.
func (r *Run) bounded(ctx context.Context, millis string) (context.Context, context.CancelFunc, error) {
	bounded, cancel, err := r.budget.Effect(ctx, millis)
	if err != nil && !errors.Is(err, task.ErrInvalid) {
		err = task.ErrUnavailable
	}
	return bounded, cancel, err
}

// gate is a lock held by filling it.
type gate chan struct{}

func (g gate) lock()   { g <- struct{}{} }
func (g gate) unlock() { <-g }

// once runs the first of its callers. Every other waits for that one.
type once struct {
	gate gate
	done bool
}

func (o *once) do(run func()) {
	o.gate.lock()
	defer o.gate.unlock()
	if o.done {
		return
	}
	o.done = true
	run()
}

// opened runs open on the first call and answers every call the same. One that did
// not come back may have left anything.
func opened[T any](open func() (T, error)) func() (T, error) {
	var value T
	err, first := task.ErrUnknown, &once{gate: make(gate, 1)}
	return func() (T, error) {
		first.do(func() { value, err = open() })
		return value, err
	}
}
