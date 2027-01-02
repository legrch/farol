package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// turn is one turn over one client.
type turn struct {
	route capabilityport.SelectedJournal
	// provider is the client inside the execution budget.
	provider  clientport.Provider
	client    clientport.ProfileClient
	authority peerport.Authority
	budget    capabilityport.Budget
	progress  clientport.ProgressRecorders
	// effects says that the turn may send: it then holds the admission binding of
	// its route. The observing turn only answers what is stored.
	effects  bool
	selected task.AdmissionBinding
}

// The reads take only the execution part of the call: a look that used all of it
// would leave no time to tell what is already known.
func (t *turn) Observe(ctx context.Context, input clientport.ObserveParams) (clientport.Observation, error) {
	window := t.budget.Execution(ctx)
	execution, cancel := window.Context, window.Cancel
	defer cancel()
	return t.client.Observe(execution, input)
}

func (t *turn) Lifecycle(ctx context.Context, input clientport.LifecycleParams) (task.Lifecycle, error) {
	window := t.budget.Execution(ctx)
	execution, cancel := window.Context, window.Cancel
	defer cancel()
	return t.client.Lifecycle(execution, input)
}

func (t *turn) FindNewTurn(ctx context.Context, input clientport.FindNewTurnParams) (*string, error) {
	window := t.budget.Execution(ctx)
	execution, cancel := window.Context, window.Cancel
	defer cancel()
	return t.client.FindNewTurn(execution, input)
}

func (t *turn) FindSteering(ctx context.Context, input clientport.FindSteeringParams) (*string, error) {
	window := t.budget.Execution(ctx)
	execution, cancel := window.Context, window.Cancel
	defer cancel()
	return t.client.FindSteering(execution, input)
}
