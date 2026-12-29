// Package session owns the one connector slot of a backend lifetime: the
// current slot, the Open attempt window, the closed origin, the original Close
// acknowledgement and the retained participant. It is their only writer, and
// it owns the Open sequence and its renewal.
//
// One injected Admission serializes every operation that reads or changes
// that state; the Service adds no lock of its own. The lock order is
// admission -> root publication IO (PublicationGate) -> host guard -> root
// guard -> root state.
// Close and Shutdown wait for the renewal join while holding only the
// admission, never the root publication IO lock the renewal poll takes.
package session

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// Root is the root-owned state the Service calls at fixed points of Close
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

// Dependencies are the Service's ports. Lifetime is the backend lifetime and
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

	// Checks and Verifier serve the connection check and the verification;
	// a nil port refuses the operation that needs it.
	Checks   repo.CheckStore
	Verifier capability.ConnectorVerifier[A]
	// Digests makes the digests of the evidence the Service holds.
	Digests capability.ConnectorDigester
}

// Service is the only writer of the connector slot state.
type Service[A any] struct {
	lifetime     context.Context
	cancel       context.CancelFunc
	admission    client.Admission
	clock        port.Clock
	timers       client.Timers
	root         Root[A]
	originalStop repo.OriginalStopValidator
	restriction  repo.StopRestriction
	unavailable  func() error
	settings     capability.ConnectorSettings
	gate         capability.PublicationGate
	home         client.ConnectorHome
	ids          client.IDs
	codec        client.ConnectorCodec
	parts        capability.ConnectorParts[A, *Slot[A]]
	journal      repo.AccessRepository
	observer     client.ConnectorObserver[A]
	checks       repo.CheckStore
	verifier     capability.ConnectorVerifier[A]
	digests      capability.ConnectorDigester

	current           *Slot[A]
	recentOpens       []time.Time // claimed Open attempts inside OpenWindow
	closed            *Closed[A]  // exact successful Close only
	closedParentID    string      // exact C7 original, never inferred from stopped state
	closedOperationID string
	closedDigest      string
	closedSequence    uint64

	// Released by the last clean ordinary Close.
	retained *Participant
}

// errDependencies reports a Service constructed without a required port.
var errDependencies = errors.New("session: missing dependency")

// New returns the Service over its ports.
func New[A any](d Dependencies[A]) (*Service[A], error) {
	if d.Lifetime == nil || d.Cancel == nil || d.Admission == nil || d.Clock == nil || d.Timers == nil || d.Root == nil || d.Unavailable == nil ||
		d.Settings == nil || d.Gate == nil || d.Home == nil || d.IDs == nil || d.Codec == nil || d.Parts == nil || d.Journal == nil || d.Observer == nil || d.Digests == nil {
		return nil, errDependencies
	}
	return &Service[A]{lifetime: d.Lifetime, cancel: d.Cancel, admission: d.Admission, clock: d.Clock, timers: d.Timers, root: d.Root,
		originalStop: d.OriginalStop, restriction: d.Restriction, unavailable: d.Unavailable, settings: d.Settings, gate: d.Gate,
		home: d.Home, ids: d.IDs, codec: d.Codec, parts: d.Parts, journal: d.Journal, observer: d.Observer,
		checks: d.Checks, verifier: d.Verifier, digests: d.Digests}, nil
}

// enter takes the one admission. A nil or ended context, or one that ends
// while waiting, is refused with the Service's refusal and takes nothing.
func (s *Service[A]) enter(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil {
		return s.unavailable()
	}
	if s.admission.Enter(ctx) != nil {
		return s.unavailable()
	}
	return nil
}
