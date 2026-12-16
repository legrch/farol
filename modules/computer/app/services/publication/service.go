// Package publication owns the root publication and admission state of one
// backend lifetime: the activation fence, the root's permanent uncertainty
// and its retirement. It is their only writer.
//
// The fence is exclusively negative authority. Withdrawal advances its
// revision and deactivates it before any Settings or native publication IO;
// only the exact current revision can be activated, once, after a known
// admission, and the last revision exhausts it permanently. Uncertainty is
// permanent: an unknown root refuses every later claim.
//
// Locks. The Service adds no lock of its own; it takes four injected gates,
// each constructed once by the composition root:
//   - E, the effects Gate, serializes publication, admission, renewal,
//     retirement and continuity IO. Entry is not cancellable.
//   - P, the approval projection RWGate, joins acknowledged time-only Store
//     changes with Settings reads.
//   - F, the fence Gate, guards the fence.
//   - R, the root state Gate, guards the uncertainty and is the claim set's
//     one Gate.
//
// The order is
//
//	session admission -> E -> P -> access Store -> connector owner ->
//	connector host guard -> F -> R -> operation ledger.
//
// F may also be held across an activated admission's callback (account
// approval, then the Chat owner; the account guard is final-Send-only). The
// callback never takes R and never reenters or mutates the root. It performs
// no native IO, except what port.CurrentExecutionAdmission narrowly allows:
// a mutation's one workspace-parent mkdir or its final file publication,
// verification or guarded undo inside inspect. The private approval-renewal publication may perform one final
// Store snapshot rename under F; staging, durability and readback stay
// outside. No claim runs inside F. Deactivate never takes E. The retiring
// flag is read and written only under E.
//
// The root publication record and its renewal still live with the
// composition root, under the same R and F (owner P10b2). They reach the
// fence and the uncertainty only through Held and Commit.
package publication

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/port"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
)

// Gate is one non-recursive lock.
type Gate interface {
	Lock()
	Unlock()
}

// RWGate is one non-recursive reader/writer lock.
type RWGate interface {
	Gate
	RLock()
	RUnlock()
}

// Claims is the root's one claim set: Claim consumes one operation ID for
// this backend lifetime or refuses it.
type Claims interface {
	Claim(operation string) error
}

// ClaimFunc adapts a function to Claims.
type ClaimFunc func(operation string) error

// Claim calls f.
func (f ClaimFunc) Claim(operation string) error { return f(operation) }

// Dependencies are the Service's ports. The four gates are the lock
// instances of the root. Claims builds the root's claim set over the State
// gate and the root's revocation, which it may read only with State held;
// New calls it once. Status reads the access Store; Continuity reads the
// exact original intent of a continuity withdrawal and refuses when the
// Store cannot. Unavailable builds the one refusal.
type Dependencies struct {
	Effects    Gate
	Projection RWGate
	Fence      Gate
	State      Gate

	Claims      func(state Gate, revoked func() bool) (Claims, error)
	Status      func(context.Context) (port.ApprovalStatus, error)
	Continuity  func(ctx context.Context, original string, phase journal.Phase, planned journal.Receipt) (port.ApprovalStatus, error)
	Unavailable func() error
}

// Service is the root publication state of one backend lifetime.
type Service struct {
	effects    Gate
	projection RWGate
	fence      Gate
	state      Gate

	claims      Claims
	status      func(context.Context) (port.ApprovalStatus, error)
	continuity  func(context.Context, string, journal.Phase, journal.Receipt) (port.ApprovalStatus, error)
	unavailable func() error

	// Guarded by fence.
	revision  uint64
	active    bool
	exhausted bool
	// Guarded by state.
	unknown bool
	// Guarded by effects.
	retiring bool
}

// ErrDependencies reports a Service constructed without a required port.
var ErrDependencies = errors.New("publication: missing dependency")

// New returns the Service over its ports, with a fresh fence at revision
// zero, and builds its claim set.
func New(d Dependencies) (*Service, error) {
	if d.Effects == nil || d.Projection == nil || d.Fence == nil || d.State == nil || d.Claims == nil || d.Status == nil ||
		d.Continuity == nil || d.Unavailable == nil {
		return nil, ErrDependencies
	}
	s := &Service{effects: d.Effects, projection: d.Projection, fence: d.Fence, state: d.State, status: d.Status,
		continuity: d.Continuity, unavailable: d.Unavailable}
	claims, err := d.Claims(d.State, s.revoked)
	if err != nil {
		return nil, err
	}
	if claims == nil {
		return nil, ErrDependencies
	}
	s.claims = claims
	return s, nil
}

// revoked is read by the claim set with the State gate held.
func (s *Service) revoked() bool { return s.unknown }

// HeldQuery names the gates the caller holds: Fence (F), State (R) and
// Effects (E).
type HeldQuery struct {
	Fence, State, Effects bool
}

// HeldResult is the root state read under the held gates: Revision, Active
// and Exhausted under F, Unknown under R and Retiring under E. A field whose
// gate the query does not name is zero.
type HeldResult struct {
	Revision          uint64
	Active, Exhausted bool
	Unknown           bool
	Retiring          bool
}

// Held reads the root state for a caller that already holds the named
// gates, as the publication record's owner does while it joins that record
// to the fence and the uncertainty. It takes no gate, reads only the fields
// those gates guard and never fails.
func (s *Service) Held(_ context.Context, q HeldQuery) (*HeldResult, error) {
	var out HeldResult
	if q.Fence {
		out.Revision, out.Active, out.Exhausted = s.revision, s.active, s.exhausted
	}
	if q.State {
		out.Unknown = s.unknown
	}
	if q.Effects {
		out.Retiring = s.retiring
	}
	return &out, nil
}
