package ledger

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// RecoveryDisposition, ReserveRecovery and ReleaseRecovery are the ledger as
// a closed connector slot's recovery reaches it: repo.ConnectorLedger.
func (r *Capability[M, P, S]) RecoveryDisposition(ctx context.Context, reserved bool) (ledger.Disposition, error) {
	out, err := r.ledger.recoveryDisposition(ctx, recoveryDispositionQuery{Reserved: reserved})
	if err != nil {
		return "", err
	}
	return out.Disposition, nil
}

// recoveryDispositionQuery asks how settled the ledger is, holding the
// recovery reservation or not.
type recoveryDispositionQuery struct {
	Reserved bool
}

// recoveryDispositionResult is the ledger's disposition.
type recoveryDispositionResult struct {
	Disposition ledger.Disposition
}

// recoveryDisposition judges every record under the Gate.
func (l *book[P]) recoveryDisposition(_ context.Context, q recoveryDispositionQuery) (*recoveryDispositionResult, error) {
	l.gate.Lock()
	defer l.gate.Unlock()
	return &recoveryDispositionResult{Disposition: l.disposition(q.Reserved)}, nil
}

// disposition judges the ledger. The caller holds the Gate.
func (l *book[P]) disposition(reserved bool) ledger.Disposition {
	return ledger.Dispose(ledger.Recovery{Ready: l.staging.Ready(), State: l.state, Reserved: reserved,
		Parent: ledger.Disposition(l.staging.Parent()), Staging: l.staging.Pending()}, l.entries)
}
