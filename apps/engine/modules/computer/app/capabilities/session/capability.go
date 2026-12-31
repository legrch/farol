// Package session owns the one connector slot of a backend lifetime: the
// current slot, the Open attempt window, the closed origin, the original Close
// acknowledgement and the retained participant. It is their only writer, and
// it owns the Open sequence and its renewal.
//
// One injected Admission serializes every operation that reads or changes
// that state; the Capability adds no lock of its own. The lock order is
// admission -> root publication IO (PublicationGate) -> host guard -> root
// guard -> root state.
// Close and Shutdown wait for the renewal join while holding only the
// admission, never the root publication IO lock the renewal poll takes.
package session

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// Root is the root-owned state the Capability calls at fixed points of Close
// and Shutdown. It stays with its current owner until that state moves.
type Root[A any] interface {
	// Claim consumes one ingress operation ID for this backend lifetime.
	Claim(operation string) error
	// DetachRenewal forgets the root renewal scope when it is the closing
	// slot's own.
	DetachRenewal(attachment A)
	// WithdrawConnector revokes one durable participant.
	WithdrawConnector(ctx context.Context, participantID string) error
}

// Dependencies are the Capability's ports. Lifetime is the backend lifetime and
// Cancel ends it; Unavailable builds the refusal every operation returns.
// A nil OriginalStop or Restriction refuses the Close that needs it. The
// remaining ports serve Open; Timers paces the slot's renewal and Journal
// reads the retained participant's liveness.
type Dependencies[A any] struct {
	Lifetime     context.Context
	Cancel       context.CancelFunc
	Admission    client.Admission
	Clock        port.Clock
	Timers       client.Timers
	Root         Root[A]
	OriginalStop repo.OriginalStopValidator
	Restriction  repo.StopRestriction
	Unavailable  func() error

	Settings capability.ConnectorSettings
	Gate     capability.PublicationGate
	Home     client.ConnectorHome
	IDs      client.IDs
	Codec    client.ConnectorCodec
	Parts    capability.ConnectorParts[A, *Slot[A]]
	Journal  repo.AccessRepository
	Observer client.ConnectorObserver[A]

	// Verifier serves the connection observation; a nil port refuses it.
	Verifier capability.ConnectorVerifier[A]
	// Confirmations records that ChatGPT called; a nil port records nothing.
	Confirmations capability.ConnectorConfirmations
}

// Capability is the only writer of the connector slot state.
type Capability[A any] struct {
	lifetime      context.Context
	cancel        context.CancelFunc
	admission     client.Admission
	clock         port.Clock
	timers        client.Timers
	root          Root[A]
	originalStop  repo.OriginalStopValidator
	restriction   repo.StopRestriction
	unavailable   func() error
	settings      capability.ConnectorSettings
	gate          capability.PublicationGate
	home          client.ConnectorHome
	ids           client.IDs
	codec         client.ConnectorCodec
	parts         capability.ConnectorParts[A, *Slot[A]]
	journal       repo.AccessRepository
	observer      client.ConnectorObserver[A]
	confirmations capability.ConnectorConfirmations
	verifier      capability.ConnectorVerifier[A]

	current           *Slot[A]
	recentOpens       []time.Time // claimed Open attempts inside openWindow
	closed            *Closed[A]  // exact successful Close only
	closedParentID    string      // exact C7 original, never inferred from stopped state
	closedOperationID string
	closedDigest      string
	closedSequence    uint64

	// Released by the last clean ordinary Close.
	retained *participant
}

var _ capability.StopConnectorEvidence = (*Capability[struct{}])(nil)

var _ capability.StartSessions = (*Capability[struct{}])(nil)

// errDependencies reports a Capability constructed without a required port.
var errDependencies = errors.New("session: missing dependency")

// New returns the Capability over its ports.
func New[A any](d Dependencies[A]) (*Capability[A], error) {
	if d.Lifetime == nil || d.Cancel == nil || d.Admission == nil || d.Clock == nil || d.Timers == nil || d.Root == nil || d.Unavailable == nil ||
		d.Settings == nil || d.Gate == nil || d.Home == nil || d.IDs == nil || d.Codec == nil || d.Parts == nil || d.Journal == nil || d.Observer == nil {
		return nil, errDependencies
	}
	return &Capability[A]{lifetime: d.Lifetime, cancel: d.Cancel, admission: d.Admission, clock: d.Clock, timers: d.Timers, root: d.Root,
		originalStop: d.OriginalStop, restriction: d.Restriction, unavailable: d.Unavailable, settings: d.Settings, gate: d.Gate,
		home: d.Home, ids: d.IDs, codec: d.Codec, parts: d.Parts, journal: d.Journal, observer: d.Observer,
		verifier: d.Verifier, confirmations: d.Confirmations}, nil
}

// enter takes the one admission. A nil or ended context, or one that ends
// while waiting, is refused with the Capability's refusal and takes nothing.
func (s *Capability[A]) enter(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil {
		return s.unavailable()
	}
	if s.admission.Enter(ctx) != nil {
		return s.unavailable()
	}
	return nil
}

// Open attempts are bounded per recent window so a launch storm cannot drain
// the finite pools behind them. Those pools remain: each Open and each Close
// claims one ingress operation ID that stays claimed for the backend lifetime
// (no count bound, never evicted; a durable record is deferred). Reconnects of
// one connector generation reuse one durable participant; a new generation or
// backend lifetime admits one more, bounded by the access Store.
const (
	openBurst  = 32
	openWindow = 10 * time.Minute
)

// reopens is when the oldest attempt of a spent window leaves it.
func (s *Capability[A]) reopens() time.Time {
	return slices.MinFunc(s.recentOpens, time.Time.Compare).Add(openWindow)
}

// openAttemptAvailable forgets claimed attempts older than openWindow and
// reports whether another fits. A clock that moved backwards keeps an attempt
// (a negative age is inside the window), so it can only delay, never widen.
func (s *Capability[A]) openAttemptAvailable() bool {
	now := s.clock.Now()
	kept := s.recentOpens[:0]
	for _, at := range s.recentOpens {
		if now.Sub(at) < openWindow {
			kept = append(kept, at)
		}
	}
	s.recentOpens = kept
	return len(kept) < openBurst
}

// closeSlot retires the current slot. Negative authority precedes all
// shutdown IO; the renewal is cancelled and joined before the endpoint closes.
// retain releases a clean slot's participant for the next Open of the same
// connector generation instead of revoking it; see participant.
func (s *Capability[A]) closeSlot(ctx context.Context, originalStopParent string, retain bool) error {
	slot := s.current
	if slot == nil {
		return nil
	}
	if slot.closing {
		return slot.closeErr
	}
	slot.closing = true
	if !retain && slot.participant != nil {
		slot.participant.background.close()
	}
	slot.guard.Close() // Negative authority precedes all shutdown IO.
	s.root.DetachRenewal(slot.attachment)
	var failures []error
	if slot.renewalCancel != nil {
		slot.renewalCancel()
		select {
		case <-slot.renewalDone:
		case <-ctx.Done():
			failures = append(failures, ctx.Err())
		}
	}
	if slot.startupUncertain {
		failures = append(failures, s.unavailable())
	}
	if slot.transport != nil {
		failures = append(failures, slot.transport.Close(ctx))
	}
	released := false
	if slot.owner != nil {
		switch {
		case originalStopParent != "":
			failures = append(failures, slot.owner.WithdrawOriginalStop(ctx, originalStopParent))
		// Release only when every earlier close step acknowledged; otherwise
		// the one durable revocation attempt below is kept, as before.
		case retain && slot.participant != nil && errors.Join(failures...) == nil && slot.owner.Release(ctx) == nil:
			released = true
		default:
			failures = append(failures, slot.owner.Withdraw(ctx))
		}
	}
	if retain && !released && slot.participant != nil {
		slot.participant.background.close()
	}
	slot.closeErr = errors.Join(failures...)
	if slot.closeErr == nil {
		s.current = nil
		if released {
			s.retained = slot.participant
		}
	}
	return slot.closeErr
}

// recoveryAuthority inspects current consent for one closed slot and never
// refreshes it or freezes retirement: normal Open's own renewal and authority
// guards still own Settings revocation and publication. The approval is
// judged under its hold, which is released before any ledger is taken.
func (s *Capability[A]) recoveryAuthority(ctx context.Context, origin client.ConnectorRecoveryOrigin) bool {
	id := s.home.Identity()
	if s.lifetime.Err() != nil || origin.OwnerID != id.OwnerID || origin.ComputerID != id.ComputerID ||
		origin.Binding.ProfileID != id.ProfileID || origin.Binding.BackendGeneration != id.BackendGeneration || origin.Binding.BuildID != id.BuildID {
		return false
	}
	return s.settings.WithApproval(ctx, origin.Publication, func(approval *authority.Approval) error {
		if approval == nil || strconv.FormatUint(approval.Generation, 10) != origin.Publication.Generation || !s.clock.Now().Before(approval.ExpiresAt) {
			return s.unavailable()
		}
		return nil
	}) == nil
}

// originalLedger is the ledger the composition selects now, and whether it is
// the very one the origin's Close named. A replacement never stands in.
func (s *Capability[A]) originalLedger(origin client.ConnectorRecoveryOrigin) (repo.ConnectorLedger, bool) {
	current := s.home.Ledger()
	return current, current != nil && origin.Ledger == current
}

// recoveryDisposition classifies the recovery of one closed slot: current
// consent first, then the original ledger. reserved asks for the view of the
// Open that holds the reservation.
func (s *Capability[A]) recoveryDisposition(ctx context.Context, origin client.ConnectorRecoveryOrigin, reserved bool) string {
	if !s.recoveryAuthority(ctx, origin) {
		return "authority_unknown"
	}
	current, original := s.originalLedger(origin)
	if !original {
		return string(ledger.Unavailable)
	}
	disposition, err := current.RecoveryDisposition(ctx, reserved)
	if err != nil {
		return string(ledger.Unavailable)
	}
	return string(disposition)
}

// participant is the known live durable participant of one slot. A clean
// ordinary Close keeps it for the next Open of the SAME connector generation in
// this backend lifetime, so reconnects do not admit one participant each. The
// generation is the exact Settings connector generation and consent receipt
// plus a participant seal derived from current approval that equals the
// retained one; time is not part of it. Anything else, owner stop, a failed
// slot and shutdown revoke instead. Volatile liveness is never retained: a
// later owner must Resume through its own host guard. A restart starts a new
// backend lifetime and a new participant.
type participant struct {
	background  *background
	Generation  string
	Publication wire.Publication
	Admission   authority.Admission
	Identity    authority.ParticipantAdmission
	Seal        authority.Participant
	revokeErr   error // a revocation was not acknowledged; only a later Open that reads the participant live asks one more
}

// Closed is the correlation for one successful Close in this backend
// lifetime, not a replacement operation journal. Only the inherited host can
// present it. Go cannot prove delivery of the Close reply or client-side
// UNKNOWN state; runtime/broker closure and client acknowledgement remain host
// admission gates. Attachment is the closed slot's; Ledger is the mutation
// ledger the Close named; Retired is set with OwnerStopped by an acknowledged
// owner stop.
type Closed[A any] struct {
	Binding      wire.Binding
	Publication  wire.Publication
	OwnerID      string
	ComputerID   string
	Ledger       repo.ConnectorLedger
	Attachment   A
	Consumed     bool
	OwnerStopped bool
	Retired      bool
	sequence     uint64
}

// Recovery is what a recovery Open of this closed slot checks.
func (c Closed[A]) Recovery() client.ConnectorRecoveryOrigin {
	return client.ConnectorRecoveryOrigin{Binding: c.Binding, Publication: c.Publication, OwnerID: c.OwnerID, ComputerID: c.ComputerID, Ledger: c.Ledger}
}

// install makes a new slot current before its first possible publication.
// Its startup stays uncertain until its Open completes.
func (s *Capability[A]) install(spec slotSpec[A]) *Slot[A] {
	slot := &Slot[A]{guard: spec.Guard, host: spec.Host, publication: spec.Publication, owner: spec.Owner,
		attachment: spec.Attachment, participantID: spec.ParticipantID, startupUncertain: true}
	s.current = slot
	return slot
}

// IdentityOf is the connector identity of the root's publication identity and
// the build, both read when called.
func IdentityOf(buildID func() string, identity func() authority.PublicationIdentity) func() client.ConnectorIdentity {
	return func() client.ConnectorIdentity {
		root := identity()
		return client.ConnectorIdentity{BuildID: buildID(), ProfileID: root.ProfileID, BackendGeneration: root.BackendGeneration,
			OwnerID: root.OwnerID, ComputerID: root.ComputerID}
	}
}
