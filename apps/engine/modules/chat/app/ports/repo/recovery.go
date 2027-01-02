package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// RecoveryHandoffs is a handoff store that its opener closes.
type RecoveryHandoffs interface {
	Handoffs
	Close() error
}

// RecoveryStores opens the terminal recorder store.
type RecoveryStores interface {
	OpenHandoffs(context.Context, OpenHandoffsParams) (RecoveryHandoffs, error)
}

type OpenHandoffsParams struct {
	Profile recovery.RecoveryProfile
	Chat    recovery.RecoveryRoot
}
