package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/port/clock"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// What the owner of the tasks does from the desktop, whatever anyone else is
// granted: see every task that no Chat turn started, and stop one. It asks no
// switch and no grant. A stop is the service's own, with the same proofs of the
// task and of Codex, sent over the owner's way.

// ownerCalls serves the owner of one profile lifetime.
type ownerCalls struct {
	d    owning
	ways capability.HandoffOwners
}

type owning struct {
	*capability.HandoffParts
	Clock clock.Clock
}

func newOwner(parts *capability.HandoffParts, now clock.Clock, ways capability.HandoffOwners) (*ownerCalls, error) {
	return &ownerCalls{d: owning{parts, now}, ways: ways}, nil
}

// owns is visible without a grant.
func (o *ownerCalls) owns(t task.Task) bool {
	return task.Owned(o.d.Origin.OwnerID, t.Parent, t.Admission.Binding)
}

// owner is the desktop's own call: there is no slot or lease that could end.
func owner(context.Context) error { return nil }
