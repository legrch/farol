package recovery

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/infra/gate"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	lifecyclerepo "github.com/legrch/farol/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/modules/chat/infra/results"
)

// Stores creates the fresh Chat owners of a prepared recovery, returning the
// stores' errors unchanged.
type Stores struct{}

var _ port.RecoveryStores = Stores{}

// Journal creates the new Chat's lifecycle journal.
func (Stores) Journal(ctx context.Context, chat port.RecoveryRoot) (port.RecoveryJournal, error) {
	journal, err := lifecyclerepo.New(ctx, lifecycleRoot(chat), limits)
	if err != nil {
		return nil, err
	}
	return journal, nil
}

// Results creates the new Chat's text results store.
func (Stores) Results(ctx context.Context, chat port.RecoveryRoot, scope port.JournalScope) (interface{ Close() error }, error) {
	store, err := results.NewNative(ctx, ctx, resultsRoot(chat), scope, results.TextLimits(), "create")
	if err != nil {
		return nil, err
	}
	return store, nil
}

// Handoffs opens the new Chat's handoff store.
func (Stores) Handoffs(ctx context.Context, p port.RecoveryProfile, chat port.RecoveryRoot) (port.RecoveryHandoffStore, error) {
	repo, err := handoffrepo.New(ctx, handoffRoots(p, chat))
	if err != nil {
		return nil, err
	}
	return repo, nil
}

// Gate is a fresh gate for one lifecycle owner.
func (Stores) Gate() port.Gate { return gate.New() }
