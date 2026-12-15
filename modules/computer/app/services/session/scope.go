package session

import (
	"context"
	"time"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/connector"
)

// Open attempts are bounded per recent window so a launch storm cannot drain
// the finite pools behind them. Those pools remain: each Open and each Close
// claims one ingress operation ID that stays claimed for the backend lifetime
// (no count bound, never evicted; a durable record is deferred). Reconnects of
// one connector generation reuse one durable participant; a new generation or
// backend lifetime admits one more, bounded by the access Store.
const (
	OpenBurst  = 32
	OpenWindow = 10 * time.Minute
)

// Scope is one held admission of a Service for the connector code that has
// not moved into the Service yet: Open, the health, polling, verification,
// connection-check, mutation, process and self-test handlers. Its methods
// read and change slot state; they exist only on a Scope obtained from Enter,
// so holding one proves the caller holds the admission. A Scope used after
// Leave panics.
//
// Scope is temporary: it is removed when Open moves into the Service (P5)
// and the handlers become module adapters over Service operations (P6).
type Scope[A any] struct {
	s    *Service[A]
	left bool
}

// Enter takes the Service's one admission and returns its Scope. A nil or
// ended context, or one that ends while waiting, is refused with the Service's
// refusal.
func Enter[A any](ctx context.Context, s *Service[A]) (*Scope[A], error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	return &Scope[A]{s: s}, nil
}

// Leave releases the admission. A second Leave panics.
func (c *Scope[A]) Leave() {
	c.held()
	c.left = true
	c.s.admission.Leave()
}

func (c *Scope[A]) held() *Service[A] {
	if c.left {
		panic("session: scope used after Leave")
	}
	return c.s
}

// slot is the current slot the caller checked; none is a programming error.
func (c *Scope[A]) slot() *Slot[A] {
	slot := c.held().current
	if slot == nil {
		panic("session: no current slot")
	}
	return slot
}

// Lifetime is the backend lifetime, cancelled by Shutdown.
func (c *Scope[A]) Lifetime() context.Context { return c.held().lifetime }

// Current is the current slot, nil when there is none.
func (c *Scope[A]) Current() *Slot[A] { return c.held().current }

// Closed is the origin of the last successful Close, if it is still kept.
func (c *Scope[A]) Closed() (Closed[A], bool) {
	s := c.held()
	if s.closed == nil {
		return Closed[A]{}, false
	}
	return *s.closed, true
}

// SameClosed reports that origin is still the kept closed origin.
func (c *Scope[A]) SameClosed(origin Closed[A]) bool {
	s := c.held()
	return s.closed != nil && s.closed.sequence == origin.sequence
}

// RetireOwnerStopPresentation retires the prior negative presentation of the
// closed origin: any new admission attempt does, even one refused before
// publication.
func (c *Scope[A]) RetireOwnerStopPresentation() {
	s := c.held()
	if s.closed != nil {
		s.closed.OwnerStopped = false
	}
}

// ConsumeRecovery consumes the closed origin for one recovery Open and
// returns it. A missing or already consumed origin reports false. The caller's
// later mismatch or policy refusal does not restore it.
func (c *Scope[A]) ConsumeRecovery() (Closed[A], bool) {
	s := c.held()
	origin := s.closed
	if origin == nil || origin.Consumed {
		return Closed[A]{}, false
	}
	origin.Consumed = true
	return *origin, true
}

// ForgetClosed drops the closed origin: a manual Open retires the old
// recovery opportunity.
func (c *Scope[A]) ForgetClosed() { c.held().closed = nil }

// OpenAttemptAvailable forgets claimed attempts older than OpenWindow and
// reports whether another fits. A clock that moved backwards keeps an attempt
// (a negative age is inside the window), so it can only delay, never widen.
func (c *Scope[A]) OpenAttemptAvailable() bool {
	s := c.held()
	now := s.clock.Now()
	kept := s.recentOpens[:0]
	for _, at := range s.recentOpens {
		if now.Sub(at) < OpenWindow {
			kept = append(kept, at)
		}
	}
	s.recentOpens = kept
	return len(kept) < OpenBurst
}

// RecordOpenAttempt counts one claimed Open attempt now.
func (c *Scope[A]) RecordOpenAttempt() {
	s := c.held()
	s.recentOpens = append(s.recentOpens, s.clock.Now())
}

// Retained is the participant the last clean ordinary Close released.
func (c *Scope[A]) Retained() (Participant, bool) {
	s := c.held()
	if s.retained == nil {
		return Participant{}, false
	}
	return *s.retained, true
}

// RetainedRevocationUnknown reports an unacknowledged revocation of the
// retained participant; it refuses every later Open.
func (c *Scope[A]) RetainedRevocationUnknown() bool {
	s := c.held()
	return s.retained != nil && s.retained.revokeErr != nil
}

// RecordRetainedRevocationFailure records the one unacknowledged revocation
// attempt of the retained participant; it is never retried.
func (c *Scope[A]) RecordRetainedRevocationFailure(err error) {
	c.held().retained.revokeErr = err
}

// ForgetRetained drops the retained participant: it is no longer live, was
// revoked, or now belongs to the slot that resumes it.
func (c *Scope[A]) ForgetRetained() { c.held().retained = nil }

// InstallSlot makes a new slot current before its first possible
// publication. Its startup stays uncertain until MarkStarted.
func (c *Scope[A]) InstallSlot(spec SlotSpec[A]) *Slot[A] {
	s := c.held()
	slot := &Slot[A]{guard: spec.Guard, host: spec.Host, publication: spec.Publication, owner: spec.Owner,
		challengeDigest: spec.ChallengeDigest, attachment: spec.Attachment, startupUncertain: true}
	s.current = slot
	return slot
}

// AttachTransport records the current slot's started endpoint, including the
// endpoint of a failed start, which its Close still settles.
func (c *Scope[A]) AttachTransport(transport port.ConnectorTransport) {
	c.slot().transport = transport
}

// RecordOpened records what the current slot's Open reports.
func (c *Scope[A]) RecordOpened(opened connector.Opened) { c.slot().opened = opened }

// RecordLaunch records the current slot's published launch file and digest.
// It writes only those two fields: the endpoint is reachable by then, and
// handlers read Binding and Execution without the admission.
func (c *Scope[A]) RecordLaunch(file, digest string) {
	slot := c.slot()
	slot.opened.LaunchFile, slot.opened.LaunchSHA256 = &file, &digest
}

// MarkStarted ends the current slot's uncertain startup.
func (c *Scope[A]) MarkStarted() { c.slot().startupUncertain = false }

// RecordParticipant records the current slot's known live participant.
func (c *Scope[A]) RecordParticipant(participant Participant) {
	c.slot().participant = &participant
}

// StartRenewal runs the current slot's renewal in its own goroutine under a
// context of the backend lifetime. The slot's Close cancels it and waits for
// it to return; Shutdown does through that Close.
func (c *Scope[A]) StartRenewal(run func(context.Context)) {
	slot := c.slot()
	ctx, cancel := context.WithCancel(c.held().lifetime)
	done := make(chan struct{})
	slot.renewalCancel, slot.renewalDone = cancel, done
	go func() {
		defer close(done)
		run(ctx)
	}()
}

// ArmStatusCheck arms the current slot for one status check: only the
// original durable Go connection-check dispatch can, and a newer check
// re-arms it.
func (c *Scope[A]) ArmStatusCheck(checkID string) {
	slot := c.slot()
	slot.expectedStatusCheckID = checkID
	slot.statusCheckID = ""
	slot.statusSendRecorded = false
}

// ResetStatusCheck disarms the current slot's status check for a bootstrap
// check, which has no status acknowledgement.
func (c *Scope[A]) ResetStatusCheck() {
	slot := c.slot()
	slot.expectedStatusCheckID = ""
	slot.statusCheckID = ""
	slot.statusSendRecorded = false
}

// BindCheckParent records the original check this slot's dispatch right
// belongs to. Restart cannot reconstruct it from the durable record.
func (c *Scope[A]) BindCheckParent(parentID string) { c.slot().checkParentID = parentID }

// RecordStatusSend records the durable Send of the armed status check.
func (c *Scope[A]) RecordStatusSend() { c.slot().statusSendRecorded = true }

// AcknowledgeStatusCheck records the socket's acknowledgement of the armed
// status check.
func (c *Scope[A]) AcknowledgeStatusCheck() {
	slot := c.slot()
	slot.statusCheckID = slot.expectedStatusCheckID
}

// RetireCheck retires the current slot's check after VERIFIED was durably
// published.
func (c *Scope[A]) RetireCheck() {
	slot := c.slot()
	slot.checkParentID = ""
	slot.expectedStatusCheckID = ""
	slot.statusCheckID = ""
	slot.statusSendRecorded = false
}
