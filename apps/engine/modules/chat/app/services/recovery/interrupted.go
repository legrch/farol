package recovery

import (
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// selectInterrupted selects preservation of an exact empty retired Chat
// incarnation with a known ACK and unknown terminal. It performs no IO, invents
// no terminal and cannot supply CleanRetirement or replay authority.
func selectInterrupted(s domainrecovery.InterruptedRetirementSelection, o domainrecovery.InterruptedRetirementObservation) (*domainrecovery.EmptyRecoveryPlan, error) {
	return domainrecovery.SelectInterrupted(s, o)
}
