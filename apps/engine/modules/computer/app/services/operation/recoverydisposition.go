package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// RecoveryDispositionQuery asks how settled the ledger is, holding the
// recovery reservation or not.
type RecoveryDispositionQuery struct {
	Reserved bool
}

// RecoveryDispositionResult is the ledger's disposition.
type RecoveryDispositionResult struct {
	Disposition ledger.Disposition
}

// RecoveryDisposition judges every record under the Gate.
func (l *Ledger[P]) RecoveryDisposition(_ context.Context, q RecoveryDispositionQuery) (*RecoveryDispositionResult, error) {
	l.gate.Lock()
	defer l.gate.Unlock()
	return &RecoveryDispositionResult{Disposition: l.disposition(q.Reserved)}, nil
}

// disposition judges the ledger. The caller holds the Gate.
func (l *Ledger[P]) disposition(reserved bool) ledger.Disposition {
	return ledger.Dispose(ledger.Recovery{Ready: l.staging.Ready(), State: l.state, Reserved: reserved,
		Parent: ledger.Disposition(l.staging.Parent()), Staging: l.staging.Pending()}, l.entries)
}
