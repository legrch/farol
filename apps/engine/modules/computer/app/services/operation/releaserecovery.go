package operation

import "context"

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
