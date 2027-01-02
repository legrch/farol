// Package session owns one client's connector slot for a backend lifetime: the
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
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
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

// Deps are the Capability's ports. Lifetime is the backend lifetime and
// Cancel ends it; Unavailable builds the refusal every operation returns.
// A nil OriginalStop or Restriction refuses the Close that needs it. The
// remaining ports serve Open; Timers paces the slot's renewal and Journal
// reads the retained participant's liveness.
type Deps[A any] struct {
	// Client is fixed for the slot's lifetime. A nil Policy refuses every Open.
	Client identity.Client
	Policy func(authority.Approval, bool, bool) (authority.Policy, authority.Ownership)

	Lifetime     context.Context
	Cancel       context.CancelFunc
	Admission    capabilityport.Admission
	Clock        clock.Clock
	Timers       clientport.Timers
	Root         Root[A]
	OriginalStop repoport.OriginalStopValidator
	Restriction  repoport.StopRestriction
	Unavailable  func() error

	Settings capabilityport.ConnectorSettings
	Gate     capabilityport.PublicationGate
	Home     clientport.ConnectorHome
	IDs      clientport.IDs
	Codec    clientport.ConnectorCodec
	Parts    capabilityport.ConnectorParts[A, *Slot[A]]
	Journal  repoport.AccessRepository
	Observer clientport.ConnectorObserver[A]

	// Verifier serves the connection observation; a nil port refuses it.
	Verifier capabilityport.ConnectorVerifier[A]
	// Confirmations records that ChatGPT called; a nil port records nothing.
	Confirmations capabilityport.ConnectorConfirmations
}

// Capability is the only writer of the connector slot state.
type Capability[A any] struct {
	client        identity.Client
	policy        func(authority.Approval, bool, bool) (authority.Policy, authority.Ownership)
	lifetime      context.Context
	cancel        context.CancelFunc
	admission     capabilityport.Admission
	clock         clock.Clock
	timers        clientport.Timers
	root          Root[A]
	originalStop  repoport.OriginalStopValidator
	restriction   repoport.StopRestriction
	unavailable   func() error
	settings      capabilityport.ConnectorSettings
	gate          capabilityport.PublicationGate
	home          clientport.ConnectorHome
	ids           clientport.IDs
	codec         clientport.ConnectorCodec
	parts         capabilityport.ConnectorParts[A, *Slot[A]]
	journal       repoport.AccessRepository
	observer      clientport.ConnectorObserver[A]
	confirmations capabilityport.ConnectorConfirmations
	verifier      capabilityport.ConnectorVerifier[A]

	current           *Slot[A]
	recentOpens       []time.Time    // claimed Open attempts inside openWindow
	closed            *closedSlot[A] // exact successful Close only
	closedParentID    string         // exact C7 original, never inferred from stopped state
	closedOperationID string
	closedDigest      string
	closedSequence    uint64

	// Released by the last clean ordinary Close.
	retained *participant
}

var _ capabilityport.StopConnectorEvidence = (*Capability[struct{}])(nil)

var _ capabilityport.StartSessions = (*Capability[struct{}])(nil)

// errDependencies reports a Capability constructed without a required port.
var errDependencies = errors.New("session: missing dependency")

// New binds one slot to a valid client. Only ChatGPT can confirm a call
// in Settings or validate an original Stop.
func New[A any](d Deps[A]) (*Capability[A], error) {
	if !d.Client.Valid() || (d.Client == identity.ClaudeLocal && (d.Confirmations != nil || d.OriginalStop != nil)) {
		return nil, errDependencies
	}
	if d.Lifetime == nil || d.Cancel == nil || d.Admission == nil || d.Clock == nil || d.Timers == nil || d.Root == nil || d.Unavailable == nil ||
		d.Settings == nil || d.Gate == nil || d.Home == nil || d.IDs == nil || d.Codec == nil || d.Parts == nil || d.Journal == nil || d.Observer == nil {
		return nil, errDependencies
	}
	// The slot of an ended lifetime would never be served.
	if d.Lifetime.Err() != nil {
		return nil, d.Unavailable()
	}
	return &Capability[A]{
		client:        d.Client,
		policy:        d.Policy,
		lifetime:      d.Lifetime,
		cancel:        d.Cancel,
		admission:     d.Admission,
		clock:         d.Clock,
		timers:        d.Timers,
		root:          d.Root,
		originalStop:  d.OriginalStop,
		restriction:   d.Restriction,
		unavailable:   d.Unavailable,
		settings:      d.Settings,
		gate:          d.Gate,
		home:          d.Home,
		ids:           d.IDs,
		codec:         d.Codec,
		parts:         d.Parts,
		journal:       d.Journal,
		observer:      d.Observer,
		verifier:      d.Verifier,
		confirmations: d.Confirmations,
	}, nil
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
	// Only a clean release keeps background commands alive for reconnect.
	released := retain && originalStopParent == "" && slot.owner != nil && slot.participant != nil &&
		errors.Join(failures...) == nil && slot.owner.Release(ctx) == nil
	if retain && !released && slot.participant != nil {
		slot.participant.background.close()
	}
	if slot.owner != nil && !released {
		failures = append(failures, s.gate.HoldWithdrawal(ctx, func(own context.Context) error {
			if originalStopParent != "" {
				return slot.owner.WithdrawOriginalStop(own, originalStopParent)
			}
			return slot.owner.Withdraw(own)
		}))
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

// install makes a new slot current before its first possible publication.
// Its startup stays uncertain until its Open completes.
func (s *Capability[A]) install(spec slotSpec[A]) *Slot[A] {
	slot := &Slot[A]{
		guard:            spec.Guard,
		host:             spec.Host,
		publication:      spec.Publication,
		owner:            spec.Owner,
		attachment:       spec.Attachment,
		participantID:    spec.ParticipantID,
		startupUncertain: true,
	}
	s.current = slot
	return slot
}

// IdentityOf is the connector identity of the root's publication identity and
// the build, both read when called.
func IdentityOf(buildID func() string, publication func() authority.PublicationIdentity) func() clientport.ConnectorIdentity {
	return func() clientport.ConnectorIdentity {
		root := publication()
		return clientport.ConnectorIdentity{
			BuildID:           buildID(),
			ProfileID:         root.ProfileID,
			BackendGeneration: root.BackendGeneration,
			OwnerID:           root.OwnerID,
			ComputerID:        root.ComputerID,
		}
	}
}
