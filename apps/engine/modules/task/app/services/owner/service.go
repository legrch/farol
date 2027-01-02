// Package owner is what the owner of the tasks does from the desktop, whatever
// anyone else is granted: see every task that no Chat turn started, give up one
// whose outcome is not known, and stop one. It asks no switch and no grant. A stop
// is the connector's own, with the same proofs of the task and of Codex, sent over
// the owner's way.
package owner

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Deps are what one engine run composes the service from.
type Deps struct {
	Run capabilityport.HandoffRun
	// Ways are for the owner's own operations over the same lifetime.
	Ways   capabilityport.HandoffOwners
	Budget capabilityport.Budget
	Clock  clock.Clock
}

// Service are the operations of the owner over the lifetime of one engine run,
// the same as the connector's.
type Service struct {
	d Deps
}

// New is nil without a part, and a nil service is not served.
func New(d Deps) *Service {
	if d.Run == nil || d.Ways == nil || d.Budget == nil || d.Clock == nil {
		return nil
	}
	return &Service{d: d}
}

// entered admits one call and opens the lifetime for it; leave ends the call.
func (s *Service) entered(effect bool) (*capabilityport.HandoffParts, func(), error) {
	leave, err := s.d.Run.Enter(effect)
	if err != nil {
		return nil, nil, err
	}
	parts, err := s.d.Run.Open()
	if err != nil {
		leave()
		return nil, nil, err
	}
	return parts, leave, nil
}

// owns is visible without a grant.
func owns(parts *capabilityport.HandoffParts, t task.Task) bool {
	return task.Owned(parts.Origin.OwnerID, t.Parent(), t.Admission().Binding)
}

// owner is the desktop's own call: there is no slot or lease that could end.
func owner(context.Context) error {
	return nil
}
