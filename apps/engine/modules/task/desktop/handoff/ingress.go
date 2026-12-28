// Package handoff is the connector ingress of the handoff operations: the methods
// of one slot, the lease and publication checks around each call, and the end of
// the lifetime that runs their tasks.
package handoff

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

const (
	// retireBudget is all that the end of the handoff takes. The run has two
	// seconds before it to shut the selected read and two after it to close the
	// read, and the desktop gives the whole of a retirement 16 s.
	retireBudget = 9 * time.Second
	// changeBudget is how long of that a change under way is waited for.
	changeBudget = 5 * time.Second

	handoffStop = "task.handoff.stop"
)

// Tasks are the handoff operations of one lifetime.
type Tasks interface {
	Catalogue(context.Context, handoffsvc.CatalogueQuery) (*handoffsvc.CatalogueResult, error)
	List(context.Context, handoffsvc.ListQuery) (*handoffsvc.ListResult, error)
	Status(context.Context, handoffsvc.StatusQuery) (*handoffsvc.StatusResult, error)
	Result(context.Context, handoffsvc.ResultQuery) (*handoffsvc.ResultResult, error)
	Operation(context.Context, handoffsvc.OperationQuery) (*handoffsvc.OperationResult, error)
	Create(context.Context, handoffsvc.CreateCommand) (*handoffsvc.CreateResult, error)
	Message(context.Context, handoffsvc.MessageCommand) (*handoffsvc.MessageResult, error)
	Continue(context.Context, handoffsvc.ContinueCommand) (*handoffsvc.ContinueResult, error)
	Stop(context.Context, handoffsvc.StopCommand) (*handoffsvc.StopResult, error)
}

// Rights are what the owner turned on. The zero value is off.
type Rights struct{ See, Control bool }

// Slot is one connector slot as a handoff call uses it: a read lease, a write
// lease, and whether its publication still names a task.
type Slot struct {
	Read, Write func(context.Context) (time.Time, func(context.Context) error, error)
	Published   func(context.Context) error
}

// Config is what one engine run composes the ingress from.
type Config struct {
	Rights Rights
	Grants capability.HandoffGrants
	// Open opens the lifetime on the first call and answers its ports.
	Open func() (handoffsvc.Dependencies, error)
	// Ways are for the owner's own methods over the same lifetime, nil without them.
	Ways   capability.HandoffOwners
	Budget *budget.Capability
	// Retire ends the lifetime that was opened, if one was, and then asks join
	// whether every call has returned.
	Retire func(ctx context.Context, join func(context.Context) bool) error
}

// Ingress serves the handoff calls of one engine run, over every slot of it. A
// nil one serves nothing and ends nothing.
type Ingress struct {
	rights Rights
	grants capability.HandoffGrants
	tasks  func() (Tasks, error)
	owned  func() (Owned, error)
	budget *budget.Capability
	retire func(context.Context, func(context.Context) bool) error

	total, patience time.Duration

	mu     sync.Mutex
	closed bool
	// ownerCalled says that an owner's call was taken.
	ownerCalled bool
	// calls are all under way, changes those of them that may change something.
	calls, changes underWay

	settling sync.Once
	settled  bool          // every change ended within its wait
	left     time.Duration // what the wait left of total

	once sync.Once
	told error // what the one end of the handoff told
}

// New is nil without the right to see and without the owner's methods.
func New(c Config) *Ingress {
	if !c.Rights.See && c.Ways == nil || c.Grants == nil || c.Open == nil || c.Budget == nil || c.Retire == nil {
		return nil
	}
	g := &Ingress{rights: c.Rights, grants: c.Grants, budget: c.Budget, retire: c.Retire,
		total: retireBudget, patience: changeBudget}
	g.tasks = sync.OnceValues(func() (Tasks, error) {
		d, err := c.Open()
		if err != nil {
			return nil, err
		}
		d.Lifetime = handoffsvc.Patient(d.Lifetime, c.Budget)
		return handoffsvc.New(d)
	})
	if c.Ways != nil {
		g.owned = sync.OnceValues(func() (Owned, error) {
			d, err := c.Open()
			if err != nil {
				return nil, err
			}
			return handoffsvc.NewOwner(d, c.Ways)
		})
	}
	return g
}

// Serves reports that the launch turned the handoff on: the owner's own methods
// alone are not that.
func (g *Ingress) Serves() bool { return g != nil && g.rights != (Rights{}) }

// Retire takes no call any more, waits for the changes under way, ends the
// lifetime, which cuts the reads, and joins them, all within one budget. Of those
// changes only a stop still sends anything. A change or a call that outlasts its
// wait leaves the outcome unknown; the lifetime ends all the same, and its end
// fences what that call can still write. The handoff is ended once: every later
// Retire tells what the first did.
func (g *Ingress) Retire(ctx context.Context) error {
	if g == nil {
		return nil
	}
	g.once.Do(func() { g.told = g.end(ctx) })
	return g.told
}

// Settle takes no call any more and waits for the changes under way, which is
// the first part of Retire and of its budget. The run asks for it alone where it
// then withdraws the publication: what a change came to is recorded under that.
func (g *Ingress) Settle(ctx context.Context) {
	if g == nil {
		return
	}
	g.settling.Do(func() {
		g.mu.Lock()
		g.closed = true
		changes := g.changes.drained()
		g.mu.Unlock()
		began := time.Now()
		wait, cancel := context.WithTimeout(ctx, g.patience)
		defer cancel()
		g.settled = await(wait, changes)
		g.left = g.total - time.Since(began)
	})
}

func (g *Ingress) end(ctx context.Context) error {
	g.Settle(ctx)
	g.mu.Lock()
	// Without the connector's methods only an owner's call opens a lifetime. Where
	// there was none, the end of the lifetime is not the handoff's to bring on.
	used := g.rights.See || g.ownerCalled
	calls := g.calls.drained()
	g.mu.Unlock()
	if !used {
		return nil
	}
	// The end of the lifetime is not cut short by the wait for the changes.
	bounded, stop := context.WithTimeout(context.WithoutCancel(ctx), g.left)
	defer stop()
	var unfinished error
	if !g.settled {
		unfinished = task.ErrUnknown
	}
	return errors.Join(unfinished, g.retire(bounded, func(ctx context.Context) bool { return await(ctx, calls) }))
}

// underWay counts calls under the mutex of the ingress, so that whether one is
// under way is known at once and not when a waiting goroutine runs.
type underWay struct {
	count int
	empty chan struct{} // closed as the last of them returns
}

func (u *underWay) add() {
	if u.count == 0 {
		u.empty = make(chan struct{})
	}
	u.count++
}

func (u *underWay) done() {
	u.count--
	if u.count == 0 {
		close(u.empty)
	}
}

// drained is closed once none is under way, which it is already where none is.
// It is asked for once no more are taken.
func (u *underWay) drained() <-chan struct{} {
	if u.empty == nil {
		u.empty = make(chan struct{})
		close(u.empty)
	}
	return u.empty
}

// await is true once done is closed. One already closed wins over an ended ctx.
func await(ctx context.Context, done <-chan struct{}) bool {
	if closed(done) {
		return true
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return closed(done)
	}
}

func closed(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

func (g *Ingress) enter(effect bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.admitted(effect)
}

// admitted counts a call in. The caller holds mu.
func (g *Ingress) admitted(effect bool) bool {
	if g.closed {
		return false
	}
	g.calls.add()
	if effect {
		g.changes.add()
	}
	return true
}

// retiring says that the end of the handoff began.
func (g *Ingress) retiring() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.closed
}

func (g *Ingress) leave(effect bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if effect {
		g.changes.done()
	}
	g.calls.done()
}

// operation asks one handoff operation and shapes what it answered.
type operation func(context.Context, Tasks, capability.HandoffCaller, envelope.Request) (shape string, value any, err error)

// Methods adds the handoff methods of one slot to base. Reads need the right to
// see; a change needs the right to control as well.
func (g *Ingress) Methods(base map[string]envelope.Method, slot Slot) map[string]envelope.Method {
	if g == nil || !g.rights.See || slot.Read == nil || slot.Write == nil || slot.Published == nil {
		return base
	}
	methods := map[string]envelope.Method{}
	maps.Copy(methods, base)
	add := func(name, shape string, effect bool, run operation) {
		methods[name] = envelope.Method{Shared: !effect, Settles: true, Handle: g.handle(name, shape, effect, slot, run)}
	}
	add("task.handoff.catalogue", "Empty", false, catalogue)
	add("task.handoff.list", "TaskHandoffListRequest", false, list)
	add("task.handoff.status", "TaskHandoffStatusRequest", false, status)
	add("task.handoff.result", "TaskHandoffResultRequest", false, result)
	add("task.handoff.operation", "TaskHandoffOperationRequest", false, stored)
	if g.rights.Control {
		add("task.handoff.create", "TaskHandoffCreate", true, create)
		add("task.handoff.message", "TaskHandoffFollow", true, message)
		add("task.handoff.continue", "TaskHandoffFollow", true, proceed)
		add(handoffStop, "TaskHandoffStop", true, stop)
	}
	return methods
}

// handle admits one call: its lease and the publication of its slot, asked
// before the operation, by it, and again before anything is told.
func (g *Ingress) handle(name, shape string, effect bool, slot Slot, run operation) func(context.Context, envelope.Request) (*envelope.Outcome, error) {
	return func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		if ctx == nil || wire.RequiresOperationID(name) != (r.OperationID != "") || ipc.ValidateJSON(r.Body) != nil || wire.Validate(shape, r.Body) != nil {
			return envelope.InvalidRequest()
		}
		if !g.enter(effect) {
			return failure(task.ErrUnavailable)
		}
		defer g.leave(effect)
		ctx = budget.Ending(ctx, r.Ending)
		if !effect {
			// A read leaves nothing to settle, so an owner's Stop ends all of it.
			reading, cancel := g.budget.Execution(ctx)
			defer cancel()
			ctx = reading
		}
		admit := slot.Read
		if effect {
			var in struct {
				DeadlineMillis string `json:"deadlineMillis"`
			}
			if json.Unmarshal(r.Body, &in) != nil {
				return envelope.InvalidRequest()
			}
			bounded, cancel, err := g.budget.Effect(ctx, in.DeadlineMillis)
			if errors.Is(err, task.ErrInvalid) {
				return failure(err)
			}
			if err != nil {
				return failure(task.ErrUnavailable)
			}
			defer cancel()
			ctx = bounded
			// Reading the grant may make the scratch folder, which only a
			// publication that still names a task may cause.
			if slot.Published(ctx) != nil {
				return failure(task.ErrUnavailable)
			}
			if g.writes(ctx) {
				admit = slot.Write
			}
		}
		deadline, current, err := admit(ctx)
		if err != nil {
			return failure(task.ErrUnavailable)
		}
		// A Stop of the connector ends what is sent for it at once: the grant may
		// still stand while the owner's change waits for this call to return.
		stopped := envelope.StopOf(ctx)
		// So does the end of the run, which comes before that of the connector: a
		// change that still waits starts no work after it. A stop ends work, so it
		// may still be sent.
		sends := effect && name != handoffStop
		// Codex gets less than the lease, so that what it did can still be told.
		leased, release := context.WithDeadline(g.budget.Until(ctx, deadline), deadline)
		defer release()
		granted := func(ctx context.Context) error {
			if current(ctx) != nil || slot.Published(ctx) != nil {
				return task.ErrUnavailable
			}
			return nil
		}
		caller := func(ctx context.Context) error {
			if stopped(ctx) || sends && g.retiring() {
				return task.ErrUnavailable
			}
			return granted(ctx)
		}
		if caller(leased) != nil {
			return failure(task.ErrUnavailable)
		}
		tasks, err := g.tasks()
		if task.Unproved(err) {
			// The journal may hold the change this one repeats.
			return failure(task.ErrUnknown)
		}
		if err != nil || tasks == nil {
			return failure(task.ErrUnavailable)
		}
		named, value, err := run(leased, tasks, caller, r)
		// A Stop alone withholds nothing here. The operation answered under it: a
		// change it did not store as unavailable, a stored one as unknown.
		if granted(leased) != nil {
			return failure(withheld(effect, err))
		}
		if err != nil {
			return failure(err)
		}
		out, ok := answer(named, value)
		if !ok {
			return failure(task.ErrUnknown)
		}
		return certain(out, value), nil
	}
}

// writes is true unless the grant of the moment is known not to write.
func (g *Ingress) writes(ctx context.Context) bool {
	grant, err := g.grants.Current(ctx)
	return err != nil || grant == nil || grant.Sandbox != "read-only"
}

// withheld tells nothing of an answer whose caller may no longer have it. A
// change that ran may be stored, by this call or by the one it repeats, whatever
// it answered: it never reads as one that was not.
func withheld(effect bool, err error) error {
	switch {
	case errors.Is(err, capability.ErrHandoffHeld):
		return capability.ErrHandoffHeld
	case effect, errors.Is(err, task.ErrUnknown):
		return task.ErrUnknown
	default:
		return task.ErrUnavailable
	}
}

func catalogue(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, _ envelope.Request) (string, any, error) {
	found, err := tasks.Catalogue(ctx, handoffsvc.CatalogueQuery{Caller: caller})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffCatalogue", wireCatalogue(found), nil
}

func list(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffListRequest
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	query := handoffsvc.ListQuery{Caller: caller}
	if in.Limit != nil {
		query.Limit = int(*in.Limit)
	}
	if in.Cursor != nil {
		query.Cursor = *in.Cursor
	}
	found, err := tasks.List(ctx, query)
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffList", wireList(found), nil
}

func status(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffStatusRequest
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	found, err := tasks.Status(ctx, handoffsvc.StatusQuery{Caller: caller, TaskID: in.TaskId, IncludeEvidence: in.IncludeEvidence != nil && *in.IncludeEvidence})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffStatus", wireStatus(found), nil
}

func result(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffResultRequest
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	found, err := tasks.Result(ctx, handoffsvc.ResultQuery{Caller: caller, TaskID: in.TaskId, DispatchID: in.DispatchId})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffResult", wireResult(found), nil
}

// stored reads what became of an operation.
func stored(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffOperationRequest
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	found, err := tasks.Operation(ctx, handoffsvc.OperationQuery{Caller: caller, OperationID: in.OperationId})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffOperation", wireOperation(found), nil
}

func create(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffCreate
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	made, err := tasks.Create(ctx, handoffsvc.CreateCommand{Caller: caller, OperationID: r.OperationID, ProjectID: in.ProjectId, ExpectedRevision: in.ExpectedRevision, Message: in.Message})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffMutation", wireMutation(made), nil
}

func message(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffFollow
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	sent, err := tasks.Message(ctx, handoffsvc.MessageCommand{Caller: caller, OperationID: r.OperationID, TaskID: in.TaskId, DispatchID: in.DispatchId, Message: in.Message})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffMutation", wireFollow(*sent), nil
}

// proceed starts the next turn of a task.
func proceed(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffFollow
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	started, err := tasks.Continue(ctx, handoffsvc.ContinueCommand{Caller: caller, OperationID: r.OperationID, TaskID: in.TaskId, DispatchID: in.DispatchId, Message: in.Message})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffMutation", wireFollow(handoffsvc.MessageResult(*started)), nil
}

func stop(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, r envelope.Request) (string, any, error) {
	var in wire.TaskHandoffStop
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	stopped, err := tasks.Stop(ctx, handoffsvc.StopCommand{Caller: caller, OperationID: r.OperationID, TaskID: in.TaskId, DispatchID: in.DispatchId})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffStopped", wireStopped(stopped), nil
}
