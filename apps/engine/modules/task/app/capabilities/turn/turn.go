package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// turn is one turn over one client.
type turn struct {
	route repo.SelectedJournal
	// provider is the client inside the execution budget.
	provider    client.Provider
	client      client.ProfileClient
	authority   peer.Authority
	budget      capability.Budget
	fingerprint client.Fingerprint
	progress    client.ProgressFactory
	// effects says that the turn may send: it then holds the admission binding of
	// its route. The observing turn only answers what is stored.
	effects  bool
	selected task.AdmissionBinding
}

// The reads take only the execution part of the call: a look that used all of it
// would leave no time to tell what is already known.
func (t *turn) Observe(ctx context.Context, binding task.Binding, at task.Reference) (client.Observation, error) {
	execution, cancel := t.budget.Execution(ctx)
	defer cancel()
	return t.client.Observe(execution, binding, at)
}

func (t *turn) Lifecycle(ctx context.Context, binding task.Binding, at task.Reference) (task.Lifecycle, error) {
	execution, cancel := t.budget.Execution(ctx)
	defer cancel()
	return t.client.Lifecycle(execution, binding, at)
}

func (t *turn) NewTurn(ctx context.Context, binding task.Binding, known task.Reference, messageID string) (string, bool, error) {
	execution, cancel := t.budget.Execution(ctx)
	defer cancel()
	return t.client.NewTurn(execution, binding, known, messageID)
}

func (t *turn) Steered(ctx context.Context, binding task.Binding, at task.Reference, messageID string) (bool, error) {
	execution, cancel := t.budget.Execution(ctx)
	defer cancel()
	return t.client.Steered(execution, binding, at, messageID)
}
