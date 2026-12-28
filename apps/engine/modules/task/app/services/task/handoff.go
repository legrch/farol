package task

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// TurnClient is the original provider client a turn runs over: what dispatches, what
// reads one exact turn, and what looks for the turn of a lost start.
type TurnClient interface {
	client.Provider
	client.TurnFinder
	Observe(context.Context, task.Binding, task.Reference) (client.Observation, error)
}

// Turns composes the Task service of one turn that no Chat started over one client,
// for the handoff.
type Turns struct {
	Fingerprint client.Fingerprint
	Progress    client.ProgressFactory
	// Budget keeps the provider inside the deadline its caller fixed.
	Budget capability.Budget
}

var _ capability.HandoffBuild = Turns{}.Build

// Build composes over the client a lifetime opened. Over an effect client the
// service owns the route's admission; over the observing client it replays.
func (t Turns) Build(route repo.SelectedJournal, over client.ProfileClient, authority peer.Authority, effects bool) (capability.HandoffTurn, error) {
	original, ok := over.(TurnClient)
	if !ok || t.Budget == nil {
		return nil, task.ErrUnavailable
	}
	providers := map[task.Provider]client.Provider{task.Codex: t.Budget.Provider(original)}
	var service *Service
	var err error
	if effects {
		service, err = NewOwned(route, authority, providers, nil, t.Fingerprint, t.Progress)
	} else {
		service, err = New(route, authority, providers, nil, t.Fingerprint, t.Progress)
	}
	if err != nil {
		return nil, err
	}
	return turn{service: service, client: original, budget: t.Budget}, nil
}

type turn struct {
	service *Service
	client  TurnClient
	budget  capability.Budget
}

// Apply runs a change on the turn the caller named, or answers a stored one with
// its receipt. A task of Codex is never resumed.
func (t turn) Apply(ctx context.Context, e capability.HandoffEffect) (none task.Receipt, err error) {
	switch e.Action {
	case task.Create:
		out, err := t.service.Create(ctx, CreateCommand{OperationID: e.OperationID, TaskID: e.TaskID, Message: e.Message, Selection: e.Selection})
		if err != nil {
			return none, err
		}
		return out.Receipt, nil
	case task.Continue:
		out, err := t.service.ContinueExact(ctx, ContinueExactCommand{OperationID: e.OperationID, TaskID: e.TaskID, Message: e.Message, ExpectedDispatchID: e.DispatchID})
		if err != nil {
			return none, err
		}
		return out.Receipt, nil
	case task.Message:
		out, err := t.service.MessageExact(ctx, MessageExactCommand{OperationID: e.OperationID, TaskID: e.TaskID, Message: e.Message, ExpectedDispatchID: e.DispatchID})
		if err != nil {
			return none, err
		}
		return out.Receipt, nil
	case task.Cancel:
		out, err := t.service.CancelExact(ctx, CancelExactCommand{OperationID: e.OperationID, TaskID: e.TaskID, ExpectedDispatchID: e.DispatchID, ExpectedReference: e.Expected, Replaces: e.Replaces})
		if err != nil {
			return none, err
		}
		return out.Receipt, nil
	}
	return none, task.ErrUnsupported
}

// The reads take only the execution part of the call: a look that used all of it
// would leave no time to tell what is already known.
func (t turn) Observe(ctx context.Context, binding task.Binding, at task.Reference) (client.Observation, error) {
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
