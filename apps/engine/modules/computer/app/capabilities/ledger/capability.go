// Package ledger owns the Computer operation ledger of one Settings mutation
// owner: the original mutation, process and scratch attempts and their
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

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// Gate is one non-recursive lock. Lock blocks until it is held; Unlock
// releases exactly one held Lock.
type Gate interface {
	Lock()
	Unlock()
}

// errDependencies reports an owner constructed without a required port.
var errDependencies = errors.New("operation: missing dependency")

// Staging is the self-test state the ledger's rules read, guarded by the
// ledger Gate: each function is called only with that Gate held and must not
// call the ledger. Ready reports the ledger's repository, workspace and
// digester; Pending a held stage, run or preflight; Parent the self-test
// parent's disposition. Retire runs once, when the ledger freezes: it
// abandons a run that admitted nothing, reading records through entry, and
// reports whether self-test work is still held.
type Staging struct {
	Ready   func() bool
	Pending func() bool
	Parent  func() string
	Retire  func(entry func(id string) ledger.Entry) bool
}

// Dependencies are the ledger's ports: its one Gate, the claim set of
// its root and the self-test state.
type Dependencies struct {
	Gate    Gate
	Claims  *claim.Capability
	Staging Staging
}

// Capability is the operation ledger of one Settings mutation owner over its own
// record. It hands out one view per attempt kind, all over the same ledger,
// and the recovery and Settings operations on it.
type Capability[M mutating, P supervised, S targeted] struct {
	ledger    *book[*row[M, P, S]]
	mutations *view[*row[M, P, S], M]
	processes *view[*row[M, P, S], P]
	stages    *view[*row[M, P, S], S]
}

// New returns an empty ledger over its ports and its three views.
// claim is how a view claims an operation ID in the root's one claim set; a
// Settings edit claims in the ledger's own Claims.
func New[M mutating, P supervised, S targeted](d Dependencies, claim func(string) error) (*Capability[M, P, S], error) {
	l, err := newBook[*row[M, P, S]](d)
	if err != nil {
		return nil, err
	}
	out := &Capability[M, P, S]{ledger: l}
	out.mutations, err = newView(l, accessorsOf(claim,
		func(r *row[M, P, S]) M { return r.Mutation },
		func(a M, run *ledger.RunToken) *row[M, P, S] {
			return &row[M, P, S]{Workspace: a.Workspace(), Path: a.Path(), Generation: a.Generation(), Pending: true, ConnectorScope: true, Run: run, Mutation: a}
		}))
	if err != nil {
		return nil, err
	}
	out.processes, err = newView(l, accessorsOf(claim,
		func(r *row[M, P, S]) P { return r.Process },
		func(a P, run *ledger.RunToken) *row[M, P, S] {
			return &row[M, P, S]{Generation: a.Generation(), Pending: true, ConnectorScope: true, Run: run, Process: a}
		}))
	if err != nil {
		return nil, err
	}
	out.stages, err = newView(l, accessorsOf(claim,
		func(r *row[M, P, S]) S { return r.Stage },
		func(a S, run *ledger.RunToken) *row[M, P, S] {
			return &row[M, P, S]{Workspace: a.Workspace(), Path: a.Path(), Generation: a.Generation(), Pending: true, Stage: a, Run: run}
		}))
	if err != nil {
		return nil, err
	}
	return out, nil
}
