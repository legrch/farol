package handoff

import (
	"context"

	"github.com/legrch/farol/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/modules/task/app/ports/client"
	"github.com/legrch/farol/modules/task/app/ports/peer"
	"github.com/legrch/farol/modules/task/app/ports/repo"
	handoffsvc "github.com/legrch/farol/modules/task/app/services/handoff"
	"github.com/legrch/farol/modules/task/app/services/profile"
	tasksvc "github.com/legrch/farol/modules/task/app/services/task"
	"github.com/legrch/farol/modules/task/domain/task"
)

// Client is the original provider client a turn runs over: what dispatches, and
// what reads one exact turn.
type Client interface {
	clientport.Provider
	Observe(context.Context, task.Binding, task.Reference) (clientport.Observation, error)
}

// Turns composes the Task service of one turn over one client.
type Turns struct {
	Fingerprint clientport.Fingerprint
	Progress    clientport.ProgressFactory
	// Budget keeps the provider inside the deadline its caller fixed.
	Budget *budget.Budget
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
	return turn{service: service, client: client}, nil
}

type turn struct {
	service *tasksvc.Service
	client  Client
}

// Apply creates, or answers a stored create with its receipt. No other change is
// served yet.
func (t turn) Apply(ctx context.Context, effect capability.HandoffEffect) (task.Receipt, error) {
	if effect.Action != task.Create {
		return task.Receipt{}, task.ErrUnsupported
	}
	out, err := t.service.Create(ctx, tasksvc.CreateCommand{OperationID: effect.OperationID, TaskID: effect.TaskID, Message: effect.Message, Selection: effect.Selection})
	if err != nil {
		return task.Receipt{}, err
	}
	return out.Receipt, nil
}

func (t turn) Observe(ctx context.Context, binding task.Binding, at task.Reference) (clientport.Observation, error) {
	return t.client.Observe(ctx, binding, at)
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
	d.Lifetime = served
	tasks, err := handoffsvc.New(d)
	if err != nil {
		return nil, err
	}
	return tasks, nil
}
