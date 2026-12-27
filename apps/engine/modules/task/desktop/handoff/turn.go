package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Client is the original provider client a turn runs over: what dispatches, what
// reads one exact turn, and what looks for the turn of a lost start.
type Client interface {
	clientport.Provider
	clientport.TurnFinder
	Observe(context.Context, task.Binding, task.Reference) (clientport.Observation, error)
}

// Turns composes the Task service of one turn over one client.
type Turns struct {
	Fingerprint clientport.Fingerprint
	Progress    clientport.ProgressFactory
	// Budget keeps the provider inside the deadline its caller fixed.
	Budget *budget.Capability
}

var _ capability.HandoffBuild = Turns{}.Build

// Build composes over the client a lifetime opened. Over an effect client the
// service owns the route's admission; over the observing client it replays.
func (t Turns) Build(route repo.SelectedJournal, over clientport.ProfileClient, authority peer.Authority, effects bool) (capability.HandoffTurn, error) {
	client, ok := over.(Client)
	if !ok || t.Budget == nil {
		return nil, task.ErrUnavailable
	}
	providers := map[task.Provider]clientport.Provider{task.Codex: t.Budget.Provider(client)}
	var service *tasksvc.Service
	var err error
	if effects {
		service, err = tasksvc.NewOwned(route, authority, providers, nil, t.Fingerprint, t.Progress)
	} else {
		service, err = tasksvc.New(route, authority, providers, nil, t.Fingerprint, t.Progress)
	}
	if err != nil {
		return nil, err
	}
	return turn{service: service, client: client, budget: t.Budget}, nil
}

type turn struct {
	service *tasksvc.Service
	client  Client
	budget  *budget.Capability
}

// Apply runs a change on the turn the caller named, or answers a stored one with
// its receipt. A task of Codex is never resumed.
func (t turn) Apply(ctx context.Context, e capability.HandoffEffect) (none task.Receipt, err error) {
	switch e.Action {
	case task.Create:
		out, err := t.service.Create(ctx, tasksvc.CreateCommand{OperationID: e.OperationID, TaskID: e.TaskID, Message: e.Message, Selection: e.Selection})
		if err != nil {
			return none, err
		}
		return out.Receipt, nil
	case task.Continue:
		out, err := t.service.ContinueExact(ctx, tasksvc.ContinueExactCommand{OperationID: e.OperationID, TaskID: e.TaskID, Message: e.Message, ExpectedDispatchID: e.DispatchID})
		if err != nil {
			return none, err
		}
		return out.Receipt, nil
	case task.Message:
		out, err := t.service.MessageExact(ctx, tasksvc.MessageExactCommand{OperationID: e.OperationID, TaskID: e.TaskID, Message: e.Message, ExpectedDispatchID: e.DispatchID})
		if err != nil {
			return none, err
		}
		return out.Receipt, nil
	case task.Cancel:
		out, err := t.service.CancelExact(ctx, tasksvc.CancelExactCommand{OperationID: e.OperationID, TaskID: e.TaskID, ExpectedDispatchID: e.DispatchID, ExpectedReference: e.Expected, Replaces: e.Replaces})
		if err != nil {
			return none, err
		}
		return out.Receipt, nil
	}
	return none, task.ErrUnsupported
}

// The reads take only the execution part of the call: a look that used all of it
// would leave no time to tell what is already known.
func (t turn) Observe(ctx context.Context, binding task.Binding, at task.Reference) (clientport.Observation, error) {
	execution, cancel := t.budget.Execution(ctx)
	defer cancel()
	return t.client.Observe(execution, binding, at)
}

func (t turn) Lifecycle(ctx context.Context, binding task.Binding, at task.Reference) (task.Lifecycle, error) {
	execution, cancel := t.budget.Execution(ctx)
	defer cancel()
	return t.client.Lifecycle(execution, binding, at)
}

func (t turn) NewTurn(ctx context.Context, binding task.Binding, known task.Reference, messageID string) (string, bool, error) {
	execution, cancel := t.budget.Execution(ctx)
	defer cancel()
	return t.client.NewTurn(execution, binding, known, messageID)
}

func (t turn) Steered(ctx context.Context, binding task.Binding, at task.Reference, messageID string) (bool, error) {
	execution, cancel := t.budget.Execution(ctx)
	defer cancel()
	return t.client.Steered(execution, binding, at, messageID)
}

// patient waits for its turn in the execution part of a call only: whoever is
// inside may wait for Codex and hear of no Stop of this caller's connector.
type patient struct {
	capability.HandoffLifetime
	budget *budget.Capability
}

func (p patient) Hold(ctx context.Context) (func(), error) {
	execution, cancel := p.budget.Execution(ctx)
	defer cancel()
	return p.HandoffLifetime.Hold(execution)
}

// Served joins the handoff operations to the lifetime that runs their tasks.
// failure is that of the lifetime's opening.
func Served(lifetime *profile.Service, failure error, turns Turns, d handoffsvc.Dependencies) (Tasks, error) {
	if failure != nil {
		return nil, failure
	}
	served, err := profile.NewHandoff(lifetime, turns.Build)
	if err != nil {
		return nil, err
	}
	d.Lifetime = patient{served, turns.Budget}
	tasks, err := handoffsvc.New(d)
	if err != nil {
		return nil, err
	}
	return tasks, nil
}
