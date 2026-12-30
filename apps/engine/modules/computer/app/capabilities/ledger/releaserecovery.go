package ledger

import "context"

// ReleaseRecovery ends the recovery reservation an Open took on this ledger.
func (r *Capability[M, P, S]) ReleaseRecovery() {
	_, _ = r.ledger.releaseRecovery(context.Background(), releaseRecoveryCommand{})
}

// releaseRecoveryCommand ends the recovery reservation.
type releaseRecoveryCommand struct{}

// releaseRecoveryResult reports the released reservation.
type releaseRecoveryResult struct{}

// releaseRecovery ends the reservation. It never freezes the ledger or
// discards a record.
func (l *book[P]) releaseRecovery(_ context.Context, _ releaseRecoveryCommand) (*releaseRecoveryResult, error) {
	l.gate.Lock()
	l.state.Reserved = false
	l.gate.Unlock()
	return &releaseRecoveryResult{}, nil
}
