package operation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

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
