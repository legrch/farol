package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// ConnectorLedger is the mutation ledger a closed connector slot's recovery is
// reserved on. RecoveryDisposition reports how settled it is; reserved asks
// for the view of the holder of the reservation. ReserveRecovery reserves it
// while it is settled and reports whether it did. ReleaseRecovery ends the
// reservation an Open took on it; the exact ledger the Close named stays the
// owner even if composition changes. Each call takes the ledger's own gate, so
// its caller holds none of the approval projection, access Store, host guard,
// F or R. A recovery Open does hold the session admission and the effects gate,
// which come before the ledger in the lock order.
type ConnectorLedger interface {
	RecoveryDisposition(ctx context.Context, reserved bool) (ledger.Disposition, error)
	ReserveRecovery(context.Context) (bool, error)
	ReleaseRecovery()
}
