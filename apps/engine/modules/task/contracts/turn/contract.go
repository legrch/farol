// Package turn publishes the turn of a thread's live task to a trusted consumer
// of the composition: finding the task, admitting one, begin, launch, settle and
// the two halves of a Cancel. It delegates to the service that owns the live
// tasks and holds nothing.
//
// A thread's task has the thread's identity; Admission is the identity of the
// admission that made it, which every later command names.
package turn

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

// Ref names one turn of a thread's task.
type Ref struct {
	Thread, Admission string
	Epoch             uint64
}

// Result is how a turn or its Cancel ended.
type Result string

const (
	Completed Result = "completed"
	Cancelled Result = "cancelled"
	Unknown   Result = "outcome_unknown"
)

// Failure is a command that was not proven. Code is the owner's word for it,
// empty when it has none. Unproven says that the change may be stored; without
// it nothing was written.
type Failure struct {
	Code     string
	Unproven bool
}

func (f *Failure) Error() string {
	if f.Code == "" {
		return "task turn failed"
	}
	return f.Code
}

// tasks is what this contract asks of the owner of the live tasks.
type tasks interface {
	Read(context.Context, owner.ReadQuery) (*owner.ReadResult, error)
	Admit(context.Context, owner.AdmitCommand) (*owner.AdmitResult, error)
	Begin(context.Context, owner.BeginCommand) (*owner.BeginResult, error)
	Launch(context.Context, owner.LaunchCommand) (*owner.LaunchResult, error)
	Settle(context.Context, owner.SettleCommand) (*owner.SettleResult, error)
	Cancel(context.Context, owner.CancelCommand) (*owner.CancelResult, error)
	Cancelled(context.Context, owner.CancelledCommand) (*owner.CancelledResult, error)
}

// Contract publishes the owner of the live tasks; it adds no lifecycle.
type Contract struct{ service tasks }

// New publishes service.
func New(service tasks) *Contract { return &Contract{service: service} }

// Find returns the admission of the thread's live task, empty when the thread
// has none. It writes nothing.
func (c *Contract) Find(ctx context.Context, thread string) (string, error) {
	result, err := c.service.Read(ctx, owner.ReadQuery{})
	if err != nil {
		return "", classify(err)
	}
	for _, task := range result.State.Tasks {
		if task.ID == thread {
			return task.TurnID, nil
		}
	}
	return "", nil
}

// Admit adds the task of a thread that has none, with its turn at the epoch
// begun, and returns the admission. A failed one names no admission.
func (c *Contract) Admit(ctx context.Context, thread string, epoch uint64) (string, error) {
	result, err := c.service.Admit(ctx, owner.AdmitCommand{Origin: owner.FromThread, Thread: thread, Epoch: epoch})
	if err != nil {
		return "", classify(err)
	}
	if result.Task == nil {
		return "", &Failure{Unproven: true}
	}
	return result.Task.TurnID, nil
}

// Begin marks a task the thread already has as running at the epoch.
func (c *Contract) Begin(ctx context.Context, ref Ref) error {
	_, err := c.service.Begin(ctx, owner.BeginCommand{ID: ref.Thread, TurnID: ref.Admission, Epoch: ref.Epoch})
	return classify(err)
}

// Launch puts a begun turn in flight.
func (c *Contract) Launch(ctx context.Context, ref Ref) error {
	_, err := c.service.Launch(ctx, owner.LaunchCommand{ID: ref.Thread, TurnID: ref.Admission, Epoch: ref.Epoch})
	return classify(err)
}

// Settle ends the turn. Result is Completed or Unknown.
func (c *Contract) Settle(ctx context.Context, ref Ref, result Result) error {
	_, err := c.service.Settle(ctx, owner.SettleCommand{ID: ref.Thread, TurnID: ref.Admission, Epoch: ref.Epoch, Result: registry.TurnResult(result)})
	return classify(err)
}

// Cancel takes the ticket a Cancel needs before the page is touched.
func (c *Contract) Cancel(ctx context.Context, ref Ref) (string, error) {
	result, err := c.service.Cancel(ctx, owner.CancelCommand{ID: ref.Thread, TurnID: ref.Admission, Epoch: ref.Epoch})
	if err != nil {
		return "", classify(err)
	}
	return result.Ticket, nil
}

// Cancelled writes what the Cancel of the ticket came to, at the thread's epoch
// of now. Result is Cancelled or Unknown.
func (c *Contract) Cancelled(ctx context.Context, ticket string, now uint64, result Result) error {
	_, err := c.service.Cancelled(ctx, owner.CancelledCommand{Ticket: ticket, Epoch: now, Result: registry.CancelResult(result)})
	return classify(err)
}

// words are the codes of the domain's refusals, spelled as the desktop app
// already reads them.
var words = []struct {
	err  error
	code string
}{
	{registry.ErrCapacity, "TASK_CAPACITY_REACHED"},
	{registry.ErrDuplicate, "TASK_ROUTE_UNAVAILABLE"},
	{registry.ErrOccupied, "LIVE_TASK_REGISTRY_NOT_EMPTY"},
	{registry.ErrMissing, "TASK_NOT_FOUND"},
	{registry.ErrIdle, "TASK_NOT_RUNNING"},
	{registry.ErrStale, "TASK_TURN_STALE"},
	{registry.ErrValue, "TASK_COMMAND_INVALID"},
	{registry.ErrRevision, owner.ErrUnavailable.Code()},
	{registry.ErrBusy, "AGENT_ALREADY_RUNNING"},
	{registry.ErrUnresolved, "AGENT_ASSIGNMENT_OUTCOME_UNKNOWN"},
}

// classify keeps the difference the consumer needs: a refusal wrote nothing, and
// everything this contract does not know may have written.
func classify(err error) error {
	if err == nil {
		return nil
	}
	var own *failure.Error
	if errors.As(err, &own) {
		kind := own.Kind()
		return &Failure{Code: own.Code(), Unproven: kind != failure.Refused && kind != failure.Unavailable}
	}
	for _, word := range words {
		if errors.Is(err, word.err) {
			return &Failure{Code: word.code}
		}
	}
	return &Failure{Unproven: true}
}
