package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// RecoveryHandoffStore is a handoff store that its opener closes.
type RecoveryHandoffStore interface {
	HandoffStore
	Close() error
}

// RecoveryStores opens the terminal recorder store.
type RecoveryStores interface {
	OpenHandoffs(context.Context, OpenHandoffsParams) (RecoveryHandoffStore, error)
}

type OpenHandoffsParams struct {
	Profile recovery.RecoveryProfile
	Chat    recovery.RecoveryRoot
}
