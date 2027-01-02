// Package publication owns the root publication and admission state of one
// backend lifetime: the activation fence, the root's permanent uncertainty,
// its retirement, the one known publication record and the attached approval
// renewals. It is their only writer.
//
// The fence is exclusively negative authority. Withdrawal advances its
// revision and deactivates it before any Settings or native publication IO;
// only the exact current revision can be activated, once, after a known
// admission, and the last revision exhausts it permanently. Uncertainty is
// permanent: an unknown root refuses every later claim.
//
// Locks. The Capability adds no lock of its own; it takes four injected gates,
// each constructed once by the composition root:
//   - E, the effects Gate, serializes publication, admission, renewal,
//     retirement and Claude withdrawal IO. ChatGPT Stop bounds its wait
//     for E. A cancelled proactive renewal stops trying E and P.
//   - P, the approval projection RWGate, joins acknowledged time-only Store
//     changes with Settings reads: a refresh holds it for writing from
//     planning through readback.
//   - F, the fence Gate, guards the fence.
//   - R, the root state Gate, guards the uncertainty, the publication record
//     and the attached renewals, and is the claim set's one Gate.
//
// The order is
//
//	slot admission -> E -> P -> access Store -> connector owner ->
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
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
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

// Deps are the Capability's ports. The four gates are the lock
// instances of the root. Claims builds the root's claim set over the State
// gate and the root's revocation, which it may read only with State held;
// New calls it once. Store is the access Store the root holds and Codec the
// receipt's bytes. Identity, Clock and NewID are read when used, never at
// construction. Timers bound a renewal readback and a bounded refresh, and
// pace that refresh's wait for a gate.
// Native reports a native
// workspace, which Approval asks for when it is called.
type Deps struct {
	Effects    Gate
	Projection RWGate
	Fence      Gate
	State      Gate

	Claims   capabilityport.ClaimsBuilder
	Store    repoport.Publications
	Codec    clientport.PublicationCodec
	Identity capabilityport.PublicationIdentity
	Clock    clientport.RootClock
	Timers   clientport.Timers
	IDs      clientport.IDs
	Native   capabilityport.NativeSupport
}

// Capability is the root publication state of one backend lifetime.
type Capability struct {
	effects    Gate
	projection RWGate
	fence      Gate
	state      Gate

	claims   capabilityport.Operations
	store    repoport.Publications
	codec    clientport.PublicationCodec
	identity capabilityport.PublicationIdentity
	clock    clientport.RootClock
	timers   clientport.Timers
	ids      clientport.IDs
	native   capabilityport.NativeSupport

	changed    chan struct{}
	activation publication.Fence // guarded by fence
	// Guarded by state. The admission bar mirrors Withdrawing for claims,
	// which must never take the fence gate.
	admissionBarred bool
	unknown         bool
	known           *publication.Known
	renewals        renewals
	// Guarded by effects.
	retiring bool
}

// errDependencies reports a Capability constructed without a required port.
var errDependencies = errors.New("publication: missing dependency")

// New returns the Capability over its ports, with a fresh fence at revision
// zero and no publication, and builds its claim set.
func New(d Deps) (*Capability, error) {
	if d.Effects == nil || d.Projection == nil || d.Fence == nil || d.State == nil || d.Claims == nil || d.Store == nil ||
		d.Codec == nil || d.Identity == nil || d.Clock == nil || d.Timers == nil || d.IDs == nil ||
		d.Native == nil {
		return nil, errDependencies
	}
	s := &Capability{
		effects:    d.Effects,
		projection: d.Projection,
		fence:      d.Fence,
		state:      d.State,
		store:      d.Store,
		codec:      d.Codec,
		identity:   d.Identity,
		clock:      d.Clock,
		timers:     d.Timers,
		ids:        d.IDs,
		native:     d.Native,
	}
	claims, err := d.Claims.BuildClaims(capabilityport.ClaimsParams{
		State: d.State,
		Root:  s,
	})
	if err != nil {
		return nil, err
	}
	if claims == nil {
		return nil, errDependencies
	}
	s.claims = claims
	return s, nil
}

// current reports, with the fence gate held, whether fence is the active
// unexhausted revision and no withdrawal is under way.
func (s *Capability) current(fence uint64) bool {
	return s.activation.Current(fence)
}

// withdraw deactivates the fence and advances it. The last revision
// exhausts it.
func (s *Capability) withdraw() (uint64, error) {
	s.fence.Lock()
	defer s.fence.Unlock()
	revision, ok := s.activation.Withdraw()
	s.notify()
	if !ok {
		return 0, workspace.Unavailable()
	}
	return revision, nil
}

// poison withdraws the fence before it marks the root unknown.
func (s *Capability) poison() {
	_, _ = s.withdraw()
	s.fence.Lock()
	defer s.fence.Unlock()
	s.state.Lock()
	s.unknown = true
	s.state.Unlock()
	s.notify()
}

// snapshot copies the record and the uncertainty under R.
func (s *Capability) snapshot() (*publication.Known, bool) {
	s.state.Lock()
	defer s.state.Unlock()
	return s.known.Clone(), s.unknown
}

// commit holds the fence for the whole commit. When the fence is still the
// withdrawn, unexhausted nonzero revision the effect started from, it runs
// the installation under the root state gate and, for an admission, activates the
// fence unless a withdrawal is under way. Otherwise the known effect crossed a
// withdrawal, or never started from one: the root becomes unknown without a
// further fence step, nothing is installed and errCrossed is returned.
func (s *Capability) commit(fence uint64, activate bool, install func()) error {
	s.fence.Lock()
	defer s.fence.Unlock()
	defer s.notify()
	if !s.activation.Inactive(fence) {
		s.state.Lock()
		s.unknown = true
		s.state.Unlock()
		return errCrossed
	}
	s.state.Lock()
	if install != nil {
		install()
	}
	s.state.Unlock()
	if activate {
		s.activation.Activate()
	}
	return nil
}

// errCrossed reports a Commit whose fence moved, was activated or was
// exhausted after the caller's known effect. The root is unknown from then
// on; the caller maps it to its own unknown outcome.
var errCrossed = errors.New("publication: fence crossed")

// disclosed types the failure of one call. Every failure of an unknown root is
// PublicationUncertain, and one that claimed and wrote nothing is a
// PublicationRefusal. A failure after the claim on a known root, and a cause
// that reports an unknown effect, keep their own classification. It takes R.
func (s *Capability) disclosed(claimed bool, err error) error {
	if err == nil {
		return nil
	}
	s.state.Lock()
	defer s.state.Unlock()
	if s.unknown {
		return &domain.PublicationUncertain{
			Cause:   err,
			Claimed: claimed,
		}
	}
	if claimed || failure.Marked(err) {
		return err
	}
	return &domain.PublicationRefusal{Cause: err}
}

// withRenewalCurrent runs inspect while one renewal, or the owner's own
// publication for a nil scope, is current. It runs under the Store gate for
// planning and participant qualification; the final post-commit liveness check
// needs no Store access and keeps the same order.
func (s *Capability) withRenewalCurrent(ctx context.Context, scope *Renewal, inspect func() error) error {
	if scope != nil {
		return scope.Owner.WithCurrent(ctx, func(binding *authority.Binding) error {
			// The concrete host guard holds F and R here; never take them again.
			id := s.identity.PublicationIdentity()
			if binding == nil || s.unknown || s.activation.Withdrawing || s.renewals.get(scope.Host.Client) != scope || s.known == nil ||
				s.known.Publication != scope.Publication || scope.Host.ProfileID != id.ProfileID ||
				scope.Host.BackendGeneration != id.BackendGeneration {
				return workspace.Unavailable()
			}
			return inspect()
		})
	}
	s.fence.Lock()
	defer s.fence.Unlock()
	s.state.Lock()
	defer s.state.Unlock()
	p, id := s.known, s.identity.PublicationIdentity()
	if ctx.Err() != nil || s.unknown || s.activation.Exhausted || s.activation.Withdrawing || p == nil ||
		strconv.FormatUint(s.activation.Revision, 10) != p.Publication.Fence ||
		p.Approval.OwnerID != id.OwnerID || p.Approval.ComputerID != id.ComputerID {
		return workspace.Unavailable()
	}
	return inspect()
}

// Builder connects a publication and its claim set under the publication state gate.
type Builder struct {
	Operations capabilityport.Operations
	Set        *claimcap.Capability
}

func (b *Builder) BuildClaims(params capabilityport.ClaimsParams) (capabilityport.Operations, error) {
	var err error
	b.Set, err = claimcap.New(claimcap.Deps{
		Gate:    params.State,
		Revoked: params.Root,
		Bar:     params.Root,
	})
	if err != nil {
		return nil, err
	}
	return b.Operations, nil
}
