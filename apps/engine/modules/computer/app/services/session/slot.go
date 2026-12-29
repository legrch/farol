package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// Slot is the one connector slot of this backend lifetime. It is not endpoint
// discovery or a second authority journal; MCP attachments never construct or
// replace it. Only the Service writes it, inside its admission. A *Slot is a
// stable identity for the slot's whole life: handlers bound to one slot
// compare it with the current one.
//
// A carries the parts the Service never inspects (for boot: the concrete
// guard, owner, route and renewal scope). The accessors return copies; none
// hands out a pointer into slot state.
type Slot[A any] struct {
	guard            capability.ConnectorRevocation
	host             connector.Host
	publication      wire.Publication
	owner            capability.ConnectorOwner
	transport        client.ConnectorTransport
	opened           connector.Opened
	attachment       A
	closing          bool
	closeErr         error
	startupUncertain bool
	participantID    string // What this slot's publication would have written.
	renewalCancel    context.CancelFunc
	renewalDone      chan struct{}

	statusCheckID         string      // Socket-only read acknowledgement; never attachment authority.
	expectedStatusCheckID string      // Only a first durable C8 dispatch can arm it.
	statusSendRecorded    bool        // Durable Send acknowledgement for the armed status check.
	checkParentID         string      // exact original C8 UUID of the check armed in this slot
	checkScope            check.Scope // exact scope the check was armed with
	challengeDigest       string      // original constructor challenge, not caller input

	// Known only after a successful Open; a clean ordinary Close retains it.
	participant *Participant
}

// slotSpec is what an Open knows when it installs its slot, before the first
// possible publication. Only Open and the test Fixture install a slot.
type slotSpec[A any] struct {
	Guard           capability.ConnectorRevocation
	Host            connector.Host
	Publication     wire.Publication
	Owner           capability.ConnectorOwner
	ChallengeDigest string
	Attachment      A
	ParticipantID   string
}

// Participant is the known live durable participant of one slot. A clean
// ordinary Close keeps it for the next Open of the SAME connector generation in
// this backend lifetime, so reconnects do not admit one participant each. The
// generation is the exact Settings connector generation and consent receipt
// plus a participant seal derived from current approval that equals the
// retained one; time is not part of it. Anything else, owner stop, a failed
// slot and shutdown revoke instead. Volatile liveness is never retained: a
// later owner must Resume through its own host guard. A restart starts a new
// backend lifetime and a new participant.
type Participant struct {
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
func (s *Service[A]) install(spec slotSpec[A]) *Slot[A] {
	slot := &Slot[A]{guard: spec.Guard, host: spec.Host, publication: spec.Publication, owner: spec.Owner,
		challengeDigest: spec.ChallengeDigest, attachment: spec.Attachment, participantID: spec.ParticipantID, startupUncertain: true}
	s.current = slot
	return slot
}

// Host is the exact host lifetime of the slot's guard.
func (s *Slot[A]) Host() connector.Host { return s.host }

// Publication is the authority publication the slot's guard is bound to.
func (s *Slot[A]) Publication() wire.Publication { return s.publication }

// Opened is everything the slot's Open has reported so far. It copies the
// whole value, so only a holder of the admission may call it before Open has
// returned; a handler that may run during Open reads Binding or Execution.
func (s *Slot[A]) Opened() connector.Opened { return s.opened }

// Binding is the binding of the slot's endpoint. Open writes it before the
// endpoint is reachable and never after.
func (s *Slot[A]) Binding() wire.Binding { return s.opened.Endpoint.Binding }

// Execution is the execution the slot's Open reported. Open writes it before
// the endpoint is reachable and never after.
func (s *Slot[A]) Execution() wire.Execution { return s.opened.Execution }

// Attachment returns the parts the Service never inspects. It is set once,
// when the slot is installed; a pointer attachment lets its owner write single
// fields that handlers running without the admission do not read.
func (s *Slot[A]) Attachment() A { return s.attachment }

// Transport is the slot's started endpoint, nil before the start.
func (s *Slot[A]) Transport() client.ConnectorTransport { return s.transport }

// Closing reports that a Close of this slot has begun.
func (s *Slot[A]) Closing() bool { return s.closing }

// StartupUncertain reports that the slot's Open has not completed.
func (s *Slot[A]) StartupUncertain() bool { return s.startupUncertain }

// ChallengeDigest is the original constructor challenge of the slot's Open.
func (s *Slot[A]) ChallengeDigest() string { return s.challengeDigest }

// CheckParentID is the original C8 check armed in this slot.
func (s *Slot[A]) CheckParentID() string { return s.checkParentID }

// ExpectedStatusCheckID is the status check ID a durable C8 dispatch armed.
func (s *Slot[A]) ExpectedStatusCheckID() string { return s.expectedStatusCheckID }

// StatusCheckID is the socket's acknowledgement of the armed status check.
func (s *Slot[A]) StatusCheckID() string { return s.statusCheckID }

// StatusSendRecorded reports the durable Send of the armed status check.
func (s *Slot[A]) StatusSendRecorded() bool { return s.statusSendRecorded }
