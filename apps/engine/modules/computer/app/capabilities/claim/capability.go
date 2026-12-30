// Package claim owns the claim set of one backend lifetime: every consumed
// Computer operation ID. It is the one set of its root: every Computer entry
// point, Chat included, claims through the same Capability.
//
// It adds no lock of its own; it takes one injected Gate, the root state Gate
// (R) of the publication service, which builds the claim set over it and
// supplies Revoked. Revoked is read under it, so a revocation and a claim stay
// one serialized decision. The order is R before the ledger's Gate: see
// capabilities/ledger.
package claim

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
)

// Gate is one non-recursive lock. Lock blocks until it is held; Unlock
// releases exactly one held Lock.
type Gate interface {
	Lock()
	Unlock()
}

// Dependencies are the claim set's ports. Gate is the root lock; Revoked
// reports the root's permanent uncertainty and is called only with Gate held;
// Valid accepts an operation ID; Unavailable builds the one claim refusal.
type Dependencies struct {
	Gate        Gate
	Revoked     func() bool
	Valid       func(string) bool
	Unavailable func() error
}

// Capability is the claim set of one backend lifetime. Nothing is evicted and no
// count refuses a claim: an ID stays claimed until the process exits, so a
// late or lost reply can never mint replacement work. A restart empties it.
type Capability struct {
	gate        Gate
	revoked     func() bool
	valid       func(string) bool
	unavailable func() error
	claimed     *fence.Fence
}

// errDependencies reports an owner constructed without a required port.
var errDependencies = errors.New("operation: missing dependency")

// New returns an empty claim set over its ports.
func New(d Dependencies) (*Capability, error) {
	if d.Gate == nil || d.Revoked == nil || d.Valid == nil || d.Unavailable == nil {
		return nil, errDependencies
	}
	return &Capability{gate: d.Gate, revoked: d.Revoked, valid: d.Valid, unavailable: d.Unavailable, claimed: fence.New()}, nil
}
