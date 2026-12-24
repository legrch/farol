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

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/modules/task/app/services/handoff"
	"github.com/legrch/farol/modules/task/domain/task"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// joinBudget is past the longest deadline of one effect.
const joinBudget = 30 * time.Second

// Tasks are the handoff operations of one lifetime.
type Tasks interface {
	Catalogue(context.Context, handoffsvc.CatalogueQuery) (*handoffsvc.CatalogueResult, error)
	List(context.Context, handoffsvc.ListQuery) (*handoffsvc.ListResult, error)
	Status(context.Context, handoffsvc.StatusQuery) (*handoffsvc.StatusResult, error)
	Result(context.Context, handoffsvc.ResultQuery) (*handoffsvc.ResultResult, error)
	Operation(context.Context, handoffsvc.OperationQuery) (*handoffsvc.OperationResult, error)
	Create(context.Context, handoffsvc.CreateCommand) (*handoffsvc.CreateResult, error)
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
	// Tasks opens the lifetime on the first call.
	Tasks  func() (Tasks, error)
	Budget *budget.Budget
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
	budget *budget.Budget
	retire func(context.Context, func(context.Context) bool) error

	mu     sync.Mutex
	closed bool
	calls  sync.WaitGroup
}

// New is nil without the right to see.
func New(c Config) *Ingress {
	if !c.Rights.See || c.Grants == nil || c.Tasks == nil || c.Budget == nil || c.Retire == nil {
		return nil
	}
	return &Ingress{rights: c.Rights, grants: c.Grants, tasks: sync.OnceValues(c.Tasks), budget: c.Budget, retire: c.Retire}
}

// Retire takes no call any more, waits for those under way and ends the
// lifetime. A call that outlasts the wait leaves the outcome unknown; the
// lifetime ends all the same, and its end fences what that call can still write.
func (g *Ingress) Retire(ctx context.Context) error {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
	done := make(chan struct{})
	go func() {
		g.calls.Wait()
		close(done)
	}()
	wait, cancel := context.WithTimeout(ctx, joinBudget)
	defer cancel()
	var joined error
	select {
	case <-done:
	case <-wait.Done():
		joined = task.ErrUnknown
	}
	// The end of the lifetime is not cut short by the wait for the calls.
	bounded, stop := context.WithTimeout(context.WithoutCancel(ctx), joinBudget)
	defer stop()
	returned := joined == nil
	return errors.Join(joined, g.retire(bounded, func(context.Context) bool { return returned }))
}

func (g *Ingress) enter() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return false
	}
	g.calls.Add(1)
	return true
}

// operation asks one handoff operation and shapes what it answered.
type operation func(context.Context, Tasks, capability.HandoffCaller, desktop.Request) (shape string, value any, err error)

// Methods adds the handoff methods of one slot to base. Reads need the right to
// see; a create needs the right to control as well.
func (g *Ingress) Methods(base map[string]desktop.Method, slot Slot) map[string]desktop.Method {
	if g == nil || slot.Read == nil || slot.Write == nil || slot.Published == nil {
		return base
	}
	methods := map[string]desktop.Method{}
	maps.Copy(methods, base)
	add := func(name, shape string, effect bool, run operation) {
		methods[name] = desktop.Method{Shared: !effect, Handle: g.handle(name, shape, effect, slot, run)}
	}
	add("task.handoff.catalogue", "Empty", false, catalogue)
	add("task.handoff.list", "TaskHandoffListRequest", false, list)
	add("task.handoff.status", "TaskHandoffStatusRequest", false, status)
	add("task.handoff.result", "TaskHandoffResultRequest", false, result)
	add("task.handoff.operation", "TaskHandoffOperationRequest", false, stored)
	if g.rights.Control {
		add("task.handoff.create", "TaskHandoffCreate", true, create)
	}
	return methods
}

// handle admits one call: its lease and the publication of its slot, asked
// before the operation, by it, and again before anything is told.
func (g *Ingress) handle(name, shape string, effect bool, slot Slot, run operation) func(context.Context, desktop.Request) (*desktop.Outcome, error) {
	return func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
		if ctx == nil || wire.RequiresOperationID(name) != (r.OperationID != "") || ipc.ValidateJSON(r.Body) != nil || wire.Validate(shape, r.Body) != nil {
			return desktop.InvalidRequest()
		}
		if !g.enter() {
			return failure(task.ErrUnavailable)
		}
		defer g.calls.Done()
		admit := slot.Read
		if effect {
			var in struct {
				DeadlineMillis string `json:"deadlineMillis"`
			}
			if json.Unmarshal(r.Body, &in) != nil {
				return desktop.InvalidRequest()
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
			if g.writes(ctx) {
				admit = slot.Write
			}
		}
		deadline, current, err := admit(ctx)
		if err != nil {
			return failure(task.ErrUnavailable)
		}
		leased, release := context.WithDeadline(ctx, deadline)
		defer release()
		caller := func(ctx context.Context) error {
			if current(ctx) != nil || slot.Published(ctx) != nil {
				return task.ErrUnavailable
			}
			return nil
		}
		if caller(leased) != nil {
			return failure(task.ErrUnavailable)
		}
		tasks, err := g.tasks()
		if err != nil || tasks == nil {
			return failure(task.ErrUnavailable)
		}
		named, value, err := run(leased, tasks, caller, r)
		if caller(leased) != nil {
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
// change that was stored, or may have been, must not read as one that was not.
func withheld(effect bool, err error) error {
	switch {
	case errors.Is(err, capability.ErrHandoffHeld):
		return capability.ErrHandoffHeld
	case errors.Is(err, task.ErrUnknown), effect && err == nil:
		return task.ErrUnknown
	default:
		return task.ErrUnavailable
	}
}

func catalogue(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, _ desktop.Request) (string, any, error) {
	found, err := tasks.Catalogue(ctx, handoffsvc.CatalogueQuery{Caller: caller})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffCatalogue", wireCatalogue(found), nil
}

func list(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, r desktop.Request) (string, any, error) {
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

func status(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, r desktop.Request) (string, any, error) {
	var in wire.TaskHandoffStatusRequest
	if json.Unmarshal(r.Body, &in) != nil {
		return "", nil, task.ErrInvalid
	}
	found, err := tasks.Status(ctx, handoffsvc.StatusQuery{Caller: caller, TaskID: in.TaskId})
	if err != nil {
		return "", nil, err
	}
	return "TaskHandoffStatus", wireStatus(found), nil
}

func result(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, r desktop.Request) (string, any, error) {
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
func stored(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, r desktop.Request) (string, any, error) {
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

func create(ctx context.Context, tasks Tasks, caller capability.HandoffCaller, r desktop.Request) (string, any, error) {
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
