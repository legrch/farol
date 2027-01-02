package repo

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// RecoveryDispositionParams asks for one client. Reserved says that this client
// holds the reservation.
type RecoveryDispositionParams struct {
	Client   identity.Client
	Reserved bool
}

// ConnectorLedger is the ledger a closed connector slot reserves for recovery.
// RecoveryDisposition judges the client's operations and shared Settings edits.
// ReserveRecovery takes the single reservation when settled. ReleaseRecovery ends
// it only for that client. The exact ledger the Close named stays the owner even
// if composition changes. Each call takes the ledger's own gate, so its caller
// holds none of the approval projection, access Store, host guard, F or R. A
// recovery Open does hold the session admission and the effects gate, which come
// before the ledger in the lock order.
type ConnectorLedger interface {
	RecoveryDisposition(context.Context, RecoveryDispositionParams) (ledger.Disposition, error)
	ReserveRecovery(context.Context, identity.Client) (bool, error)
	ReleaseRecovery(identity.Client)
}
