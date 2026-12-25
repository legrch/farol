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

// ReserveRecoveryCommand asks to hold the ledger for one recovery Open.
type ReserveRecoveryCommand struct{}

// ReserveRecoveryResult reports whether the reservation was taken.
type ReserveRecoveryResult struct {
	Reserved bool
}

// ReserveRecovery holds the ledger for one recovery Open when it is settled,
// in the same critical section that judges it. Every admission rechecks the
// reservation under the same Gate.
func (l *Ledger[P]) ReserveRecovery(_ context.Context, _ ReserveRecoveryCommand) (*ReserveRecoveryResult, error) {
	l.gate.Lock()
	defer l.gate.Unlock()
	if l.disposition(false) != ledger.SettledLedger {
		return &ReserveRecoveryResult{}, nil
	}
	l.state.Reserved = true
	return &ReserveRecoveryResult{Reserved: true}, nil
}

// ReleaseRecoveryCommand ends the recovery reservation.
type ReleaseRecoveryCommand struct{}

// ReleaseRecoveryResult reports the released reservation.
type ReleaseRecoveryResult struct{}

// ReleaseRecovery ends the reservation. It never freezes the ledger or
// discards a record.
func (l *Ledger[P]) ReleaseRecovery(_ context.Context, _ ReleaseRecoveryCommand) (*ReleaseRecoveryResult, error) {
	l.gate.Lock()
	l.state.Reserved = false
	l.gate.Unlock()
	return &ReleaseRecoveryResult{}, nil
}

// disposition judges the ledger. The caller holds the Gate.
func (l *Ledger[P]) disposition(reserved bool) ledger.Disposition {
	return ledger.Dispose(ledger.Recovery{Ready: l.staging.Ready(), State: l.state, Reserved: reserved,
		Parent: ledger.Disposition(l.staging.Parent()), Staging: l.staging.Pending()}, l.entries)
}
