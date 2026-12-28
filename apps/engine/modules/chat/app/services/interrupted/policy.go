// Package interrupted selects preservation of an exact empty retired
// Chat incarnation with a known ACK and unknown terminal. It performs no IO,
// invents no terminal and cannot supply CleanRetirement or replay authority.
package interrupted

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// Planner lends the interrupted retirement selection to the empty recovery
// service as its port.
type Planner struct{}

// Select applies the domain's rule unchanged.
func (Planner) Select(s domainrecovery.InterruptedRetirementSelection, o domainrecovery.InterruptedRetirementObservation, validator capability.EmptyRecoveryRecordValidator) (*domainrecovery.EmptyRecoveryPlan, error) {
	return domainrecovery.SelectInterrupted(s, o, validator)
}

var _ capability.InterruptedRecoveryPlanner = Planner{}
