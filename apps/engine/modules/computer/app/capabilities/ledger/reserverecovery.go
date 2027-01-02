package ledger

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// ReserveRecovery reserves the settled ledger and reports whether it did.
func (r *Capability[M, P]) ReserveRecovery(ctx context.Context, client identity.Client) (bool, error) {
	out, err := r.ledger.reserveRecovery(ctx, reserveRecoveryCommand{Client: client})
	if err != nil {
		return false, err
	}
	return out.Reserved, nil
}

// reserveRecoveryCommand asks to hold the ledger for one recovery Open.
type reserveRecoveryCommand struct {
	Client identity.Client
}

// reserveRecoveryResult reports whether the reservation was taken.
type reserveRecoveryResult struct {
	Reserved bool
}

// reserveRecovery holds the ledger for one recovery Open when it is settled,
// in the same critical section that judges it. Every admission rechecks the
// reservation under the same Gate.
func (l *book[P]) reserveRecovery(_ context.Context, cmd reserveRecoveryCommand) (*reserveRecoveryResult, error) {
	l.gate.Lock()
	defer l.gate.Unlock()
	if l.state.Reserved != "" || l.disposition(cmd.Client, false) != ledger.SettledLedger {
		return &reserveRecoveryResult{}, nil
	}
	l.state.Reserved = cmd.Client
	return &reserveRecoveryResult{Reserved: true}, nil
}
