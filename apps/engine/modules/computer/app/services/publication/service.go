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
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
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
	Publication  wire.Publication
	Approval     authority.Approval
	Task         any
	Renewable    bool
	Current      *authority.Approval
	RefreshCount uint64
}

// currentApproval is the latest acknowledged approval: the last renewal's,
// or the published one.
func (k *Known) currentApproval() authority.Approval {
	if k.Current != nil {
		return k.Current.Clone()
	}
	return k.Approval.Clone()
}

// Expiry is when the latest acknowledged approval ends, zero without a record.
func (k *Known) Expiry() time.Time {
	if k == nil {
		return time.Time{}
	}
	return k.currentApproval().ExpiresAt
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
	Publication wire.Publication
	Host        connector.Host
	Seal        connector.ExecutionCeiling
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

	activation publication.Fence // guarded by fence
	// Guarded by state. The admission bar mirrors Withdrawing for claims,
	// which must never take the fence gate.
	admissionBarred bool
	unknown         bool
	known           *Known
	renewal         *Renewal
	// Guarded by effects.
	retiring bool
}

// errDependencies reports a Service constructed without a required port.
var errDependencies = errors.New("publication: missing dependency")

// New returns the Service over its ports, with a fresh fence at revision
// zero and no publication, and builds its claim set.
func New(d Dependencies) (*Service, error) {
	if d.Effects == nil || d.Projection == nil || d.Fence == nil || d.State == nil || d.Claims == nil || d.Store == nil ||
		d.Codec == nil || d.Identity == nil || d.Clock == nil || d.Timers == nil || d.NewID == nil || d.Unavailable == nil ||
		d.PublicationUnknown == nil {
		return nil, errDependencies
	}
	s := &Service{effects: d.Effects, projection: d.Projection, fence: d.Fence, state: d.State, store: d.Store, codec: d.Codec,
		identity: d.Identity, clock: d.Clock, timers: d.Timers, newID: d.NewID, unavailable: d.Unavailable,
		publicationUnknown: d.PublicationUnknown}
	claims, err := d.Claims(d.State, s.revoked)
	if err != nil {
		return nil, err
	}
	if claims == nil {
		return nil, errDependencies
	}
	s.claims = claims
	return s, nil
}
