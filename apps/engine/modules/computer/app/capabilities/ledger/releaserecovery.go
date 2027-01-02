package ledger

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// ReleaseRecovery ends the reservation only for the client that took it.
func (r *Capability[M, P]) ReleaseRecovery(client identity.Client) {
	_, _ = r.ledger.releaseRecovery(context.Background(), releaseRecoveryCommand{Client: client})
}

// releaseRecoveryCommand ends the recovery reservation.
type releaseRecoveryCommand struct {
	Client identity.Client
}

// releaseRecoveryResult reports the released reservation.
type releaseRecoveryResult struct{}

// releaseRecovery ends the reservation. It never freezes the ledger or
// discards a record.
func (l *book[P]) releaseRecovery(_ context.Context, cmd releaseRecoveryCommand) (*releaseRecoveryResult, error) {
	l.gate.Lock()
	if l.state.Reserved == cmd.Client {
		l.state.Reserved = ""
	}
	l.gate.Unlock()
	return &releaseRecoveryResult{}, nil
}
