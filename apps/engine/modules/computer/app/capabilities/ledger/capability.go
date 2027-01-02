// Package ledger owns the Computer operation ledger of one Settings mutation
// owner: the original mutation and process attempts and their
// admission state. It is their only owner; boot and the services that keep
// attempts on its records reach them only through its operations and through a
// per-kind view. Its records claim operation IDs through the claim set of its
// root, which outlives it: see capabilities/claim.
//
// It adds no lock of its own; it takes one injected Gate.
//   - The ledger Gate (L) is the one ledger lock. Every ledger operation and
//     every view takes it, and no other lock guards ledger state.
//   - The order is R before L, R being the claim set's root Gate: ledger state
//     is read inside access snapshots that already hold the root lock. Claim is
//     therefore never called while the ledger Gate is held; an admission
//     inserts its record, releases L, and only then claims.
package ledger

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// errDependencies reports an owner constructed without a required port.
var errDependencies = errors.New("operation: missing dependency")

// Deps are the ledger's ports: its one Gate, the claim set of
// its root and whether it has its repository, workspace and digester. Ready is
// called only with the Gate held and must not call the ledger.
type Deps struct {
	// Gate is one non-recursive lock. Lock blocks until it is held; Unlock releases exactly one held Lock.
	Gate   gate.Gate
	Claims capabilityport.Claims
	Ready  capabilityport.Readiness
}

// Capability is the operation ledger of one Settings mutation owner over its own
// record. It hands out one view per attempt kind, all over the same ledger,
// and the recovery and Settings operations on it.
type Capability[M mutating, P supervised] struct {
	ledger    *book[*row[M, P]]
	mutations *view[*row[M, P], M]
	processes *view[*row[M, P], P]
}

// New returns an empty ledger over its ports and its two views.
// claim is how a view claims an operation ID in the root's one claim set; a
// Settings edit claims in the ledger's own Claims.
func New[M mutating, P supervised](d Deps, verify capabilityport.Operations) (*Capability[M, P], error) {
	l, err := newBook[*row[M, P]](d)
	if err != nil {
		return nil, err
	}
	out := &Capability[M, P]{ledger: l}
	out.mutations, err = newView(l, accessorsOf(verify,
		func(r *row[M, P]) M { return r.Mutation },
		func(a M) *row[M, P] {
			return &row[M, P]{
				Workspace:      a.Workspace(),
				Path:           a.Path(),
				Generation:     a.Generation(),
				Client:         a.Client(),
				Pending:        true,
				ConnectorScope: true,
				Mutation:       a,
			}
		}))
	if err != nil {
		return nil, err
	}
	out.processes, err = newView(l, accessorsOf(verify,
		func(r *row[M, P]) P { return r.Process },
		func(a P) *row[M, P] {
			return &row[M, P]{
				Generation:     a.Generation(),
				Client:         a.Client(),
				Pending:        true,
				ConnectorScope: true,
				Process:        a,
			}
		}))
	if err != nil {
		return nil, err
	}
	return out, nil
}
