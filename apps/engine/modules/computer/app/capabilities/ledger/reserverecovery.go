package ledger

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// ReserveRecovery reserves the settled ledger and reports whether it did.
func (r *Capability[M, P, S]) ReserveRecovery(ctx context.Context) (bool, error) {
	out, err := r.ledger.reserveRecovery(ctx, reserveRecoveryCommand{})
	if err != nil {
		return false, err
	}
	return out.Reserved, nil
}

// reserveRecoveryCommand asks to hold the ledger for one recovery Open.
type reserveRecoveryCommand struct{}

// reserveRecoveryResult reports whether the reservation was taken.
type reserveRecoveryResult struct {
	Reserved bool
}

// reserveRecovery holds the ledger for one recovery Open when it is settled,
// in the same critical section that judges it. Every admission rechecks the
// reservation under the same Gate.
func (l *book[P]) reserveRecovery(_ context.Context, _ reserveRecoveryCommand) (*reserveRecoveryResult, error) {
	l.gate.Lock()
	defer l.gate.Unlock()
	if l.disposition(false) != ledger.SettledLedger {
		return &reserveRecoveryResult{}, nil
	}
	l.state.Reserved = true
	return &reserveRecoveryResult{Reserved: true}, nil
}
