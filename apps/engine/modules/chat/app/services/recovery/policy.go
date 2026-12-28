// Package recovery selects a bounded empty-storage maintenance operation.
// It never manufactures retirement, restores a handle or authorizes provider IO.
package recovery

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// Planner lends the empty recovery selection to another recovery as its port.
type Planner struct{}

var _ capability.EmptyRecoveryPlanner = Planner{}

// Select applies the domain's rule unchanged.
func (Planner) Select(s domainrecovery.EmptyRecoverySelection, o domainrecovery.EmptyRecoveryObservation, validator capability.EmptyRecoveryRecordValidator) (*domainrecovery.EmptyRecoveryPlan, error) {
	return domainrecovery.SelectEmpty(s, o, validator)
}
