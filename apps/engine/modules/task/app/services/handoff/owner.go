package handoff

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	codexdomain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// What the owner of the tasks does from the desktop, whatever anyone else is
// granted: see every task that no Chat turn started, and stop one. It asks no
// switch and no grant. A stop is the service's own, with the same proofs of the
// task and of Codex, sent over the owner's way.

// ownerCalls serves the owner of one profile lifetime.
type ownerCalls struct {
	d    Dependencies
	ways capability.HandoffOwners
}

// newOwner needs of d the Origin, Journal, Lifetime, Access, Observation,
// Effects and Clock. Grants are
// never asked.
func newOwner(d Dependencies, ways capability.HandoffOwners) (*ownerCalls, error) {
	if d.Origin == (codexdomain.ProfileOrigin{}) || d.Journal == nil || d.Lifetime == nil || d.Access == nil || d.Observation == nil || d.Effects == nil || d.Clock == nil || ways == nil {
		return nil, task.ErrUnavailable
	}
	return &ownerCalls{d: d, ways: ways}, nil
}

// owns is visible without a grant.
func (o *ownerCalls) owns(t task.Task) bool {
	return task.Owned(o.d.Origin.OwnerID, t.Parent, t.Admission.Binding)
}

// owner is the desktop's own call: there is no slot or lease that could end.
func owner(context.Context) error { return nil }
