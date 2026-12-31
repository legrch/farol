package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// RecoveryHandoffStore keeps its fence until Close.
type RecoveryHandoffStore interface {
	HandoffStore
	Fence(ctx context.Context) error
	Close() error
}

// RecoveryStores opens the terminal recorder store.
type RecoveryStores interface {
	Handoffs(context.Context, HandoffsParams) (RecoveryHandoffStore, error)
}

type HandoffsParams struct {
	Profile recovery.RecoveryProfile
	Chat    recovery.RecoveryRoot
}
