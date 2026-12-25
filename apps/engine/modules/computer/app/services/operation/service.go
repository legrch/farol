// Package operation owns the Computer operation registry of one backend
// lifetime: the claim set of every consumed operation ID, and the bounded
// operation ledger of original mutation, process and scratch attempts with
// its admission state. It is their only owner; boot and the services that
// keep attempts on its records reach them only through these operations and
// through a per-kind View.
//
// Two owners with different lifetimes live here. A Service is the claim set
// of one root: every Computer entry point, Chat included, claims through the
// same Service. A Ledger belongs to one Settings mutation owner and claims
// only through its root's Service.
//
// Locks. Neither owner adds a lock of its own; each takes one injected Gate.
//   - The claim Gate is the root state Gate (R) of the publication service,
//     which builds the claim set over it and supplies Revoked. Revoked is
//     read under it, so a revocation and a claim stay one serialized
//     decision.
//   - The ledger Gate (L) is the one ledger lock. Every ledger operation and
//     every View takes it, and no other lock guards ledger state.
//   - The order is R before L: ledger state is read inside access snapshots
//     that already hold the root lock. Claim is therefore never called while
//     the ledger Gate is held; an admission inserts its record, releases L,
//     and only then claims.
package operation

import (
	"context"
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

// Service is the claim set of one backend lifetime. Nothing is evicted and no
// count refuses a claim: an ID stays claimed until the process exits, so a
// late or lost reply can never mint replacement work. A restart empties it.
type Service struct {
	gate        Gate
	revoked     func() bool
	valid       func(string) bool
	unavailable func() error
	claimed     *fence.Fence
}

// ErrDependencies reports an owner constructed without a required port.
var ErrDependencies = errors.New("operation: missing dependency")

// New returns an empty claim set over its ports.
func New(d Dependencies) (*Service, error) {
	if d.Gate == nil || d.Revoked == nil || d.Valid == nil || d.Unavailable == nil {
		return nil, ErrDependencies
	}
	return &Service{gate: d.Gate, revoked: d.Revoked, valid: d.Valid, unavailable: d.Unavailable, claimed: fence.New()}, nil
}

// ClaimCommand consumes one operation ID.
type ClaimCommand struct {
	OperationID string
}

// ClaimResult reports a fresh claim.
type ClaimResult struct{}

// Claim consumes the ID for this lifetime. After a revocation, for an invalid
// ID and for any ID claimed before, whatever its outcome, it refuses with the
// one refusal and changes nothing. The context is not consulted: a claim
// never waits and is decided by the claim set alone.
func (s *Service) Claim(_ context.Context, cmd ClaimCommand) (*ClaimResult, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.revoked() || !s.valid(cmd.OperationID) || s.claimed.Claim(cmd.OperationID) != nil {
		return nil, s.unavailable()
	}
	return &ClaimResult{}, nil
}
