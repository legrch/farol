package recovery

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
)

// Stores creates the fresh Chat owners of a prepared recovery, returning the
// stores' errors unchanged. Rules are the handoff store's canonical record
// rules.
type Stores struct{ rules capability.HandoffRules }

// NewStores binds the record rules, so no composition can omit them.
func NewStores(rules capability.HandoffRules) Stores { return Stores{rules: rules} }

var _ repo.RecoveryStores = Stores{}

// Journal creates the new Chat's lifecycle journal.
func (Stores) Journal(ctx context.Context, chat recovery.RecoveryRoot) (repo.RecoveryJournal, error) {
	journal, err := lifecyclerepo.New(ctx, lifecycleRoot(chat), limits)
	if err != nil {
		return nil, err
	}
	return journal, nil
}

// Results creates the new Chat's text results store.
func (Stores) Results(ctx context.Context, chat recovery.RecoveryRoot, scope journal.Scope) (interface{ Close() error }, error) {
	store, err := result.NewNative(ctx, ctx, resultsRoot(chat), scope, result.TextLimits(), "create")
	if err != nil {
		return nil, err
	}
	return store, nil
}

// Handoffs opens the new Chat's handoff store.
func (s Stores) Handoffs(ctx context.Context, p recovery.RecoveryProfile, chat recovery.RecoveryRoot) (repo.RecoveryHandoffStore, error) {
	repo, err := handoffrepo.New(ctx, handoffRoots(p, chat, s.rules))
	if err != nil {
		return nil, err
	}
	return repo, nil
}

// Gate is a fresh gate for one lifecycle owner.
func (Stores) Gate() owner.Gate { return gate.New() }
