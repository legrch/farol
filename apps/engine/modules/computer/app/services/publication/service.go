// Package publication owns the root publication and admission state of one
// backend lifetime: the activation fence, the root's permanent uncertainty,
// its retirement, the one known publication record and the attached approval
// renewal. It is their only writer.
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
//     retirement and continuity IO. Entry is not cancellable, except for the
//     proactive renewal poll, which stops trying E and P when it ends.
//   - P, the approval projection RWGate, joins acknowledged time-only Store
//     changes with Settings reads: a refresh holds it for writing from
//     planning through readback.
//   - F, the fence Gate, guards the fence.
//   - R, the root state Gate, guards the uncertainty, the publication record
//     and the attached renewal, and is the claim set's one Gate.
//
// The order is
//
//	session admission -> E -> P -> access Store -> connector owner ->
//	connector host guard -> F -> R -> operation ledger.
//
// F may also be held across an activated admission's callback (account
// approval, then the Chat owner; the account guard is final-Send-only). The
// callback never takes R and never reenters or mutates the root. It performs
// no native IO, except what peer.CurrentTaskAdmission narrowly allows:
// a mutation's one workspace-parent mkdir or its final file publication,
// verification or guarded undo inside inspect. The private approval-renewal
// publication may perform one final Store snapshot rename under F; staging,
// durability and readback stay outside. No claim runs inside F. Deactivate
// never takes E. The retiring flag is read and written only under E.
//
// A renewal's connector currentness check runs inside the slot owner's
// WithCurrent, whose host Guard already holds F and then R; it reads the
// record, the uncertainty and the attached renewal there without taking a
// gate again.
package publication

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Gate is one non-recursive lock. TryLock takes it only when it is free and
// never waits.
type Gate interface {
	Lock()
	TryLock() bool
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
// New calls it once. Store is the access Store the root holds and Codec the
// receipt's bytes. Identity, Clock and NewID are read when used, never at
// construction. Timers bound a renewal readback and a bounded refresh, and
// pace that refresh's wait for a gate.
// Unavailable builds the one refusal and PublicationUnknown the outcome of a
// publication whose Store effect may have happened.
type Dependencies struct {
	Effects    Gate
	Projection RWGate
	Fence      Gate
	State      Gate

	Claims             func(state Gate, revoked func() bool) (Claims, error)
	Store              repo.PublicationStore
	Codec              client.PublicationCodec
	Identity           func() authority.PublicationIdentity
	Clock              func() port.Clock
	Timers             client.Timers
	NewID              func() (string, error)
	Unavailable        func() error
	PublicationUnknown func() error
}

// Known is one acknowledged publication: its receipt identity, the published
// approval, the opaque selection Task's publication peer derived for it, the
// standing renewal consent and the renewal state. The Service only stores the
// selection and hands it back. The Service keeps the record; every reader
// gets a shallow copy.
type Known struct {
	Publication  connector.Publication
	Approval     authority.Approval
	Task         any
	Renewable    bool
	Current      *authority.Approval
	RefreshCount uint64
}

// CurrentApproval is the latest acknowledged approval: the last renewal's,
// or the published one.
func (k *Known) CurrentApproval() authority.Approval {
	if k.Current != nil {
		return k.Current.Clone()
	}
	return k.Approval.Clone()
}

// Carried is the selection the record carries, nil without a record.
func (k *Known) Carried() any {
	if k == nil {
		return nil
	}
	return k.Task
}

// Renewal joins one live connector slot to the publication it renews: the
// slot's owner admission, the publication and host the slot is bound to and
// its execution ceiling. Its pointer identity is the attached renewal.
type Renewal struct {
	Owner       peer.CurrentTaskAdmission
	Publication connector.Publication
	Host        repo.ConnectorHost
	Seal        capability.ConnectorExecutionCeiling
}

// Service is the root publication state of one backend lifetime.
type Service struct {
	effects    Gate
	projection RWGate
	fence      Gate
	state      Gate

	claims             Claims
	store              repo.PublicationStore
	codec              client.PublicationCodec
	identity           func() authority.PublicationIdentity
	clock              func() port.Clock
	timers             client.Timers
	newID              func() (string, error)
	unavailable        func() error
	publicationUnknown func() error

	// Guarded by fence.
	revision  uint64
	active    bool
	exhausted bool
	// A withdrawal that may wait stands from before its wait until a
	// publication at a fence later than withdrawingAt is acknowledged.
	withdrawing   bool
	withdrawingAt uint64
	// Guarded by state.
	unknown bool
	known   *Known
	renewal *Renewal
	// Guarded by effects.
	retiring bool
}

// ErrDependencies reports a Service constructed without a required port.
var ErrDependencies = errors.New("publication: missing dependency")

// New returns the Service over its ports, with a fresh fence at revision
// zero and no publication, and builds its claim set.
func New(d Dependencies) (*Service, error) {
	if d.Effects == nil || d.Projection == nil || d.Fence == nil || d.State == nil || d.Claims == nil || d.Store == nil ||
		d.Codec == nil || d.Identity == nil || d.Clock == nil || d.Timers == nil || d.NewID == nil || d.Unavailable == nil ||
		d.PublicationUnknown == nil {
		return nil, ErrDependencies
	}
	s := &Service{effects: d.Effects, projection: d.Projection, fence: d.Fence, state: d.State, store: d.Store, codec: d.Codec,
		identity: d.Identity, clock: d.Clock, timers: d.Timers, newID: d.NewID, unavailable: d.Unavailable,
		publicationUnknown: d.PublicationUnknown}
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
// Effects (E). Known asks for a copy of the record; it needs State.
type HeldQuery struct {
	Fence, State, Effects bool
	Known                 bool
}

// HeldResult is the root state read under the held gates: Revision, Active
// and Exhausted under F, Unknown and Known under R and Retiring under E. A
// field whose gate the query does not name is zero. Known is a copy.
type HeldResult struct {
	Revision          uint64
	Active, Exhausted bool
	Unknown           bool
	Known             *Known
	Retiring          bool
}

// Held reads the root state for a caller that already holds the named
// gates, as the borrowers of the root's gates do until their state moves
// (P10c to P10f). It takes no gate, reads only the fields those gates guard
// and never fails.
func (s *Service) Held(_ context.Context, q HeldQuery) (*HeldResult, error) {
	var out HeldResult
	if q.Fence {
		out.Revision, out.Active, out.Exhausted = s.revision, s.active, s.exhausted
	}
	if q.State {
		out.Unknown = s.unknown
		if q.Known {
			out.Known = s.knownCopy()
		}
	}
	if q.Effects {
		out.Retiring = s.retiring
	}
	return &out, nil
}

// knownCopy copies the record with its own published and renewed approvals,
// so no reader can change the root state; the caller holds R. Task stays
// shared: it is opaque here, and Amend replaces the value without changing it.
func (s *Service) knownCopy() *Known {
	if s.known == nil {
		return nil
	}
	out := *s.known
	out.Approval = s.known.Approval.Clone()
	if s.known.Current != nil {
		current := s.known.Current.Clone()
		out.Current = &current
	}
	return &out
}
