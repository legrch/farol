package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// HealthQuery asks for the connection health of the slot Binding names. The
// caller has already validated the request's wire shape and converted its
// snapshot; a nil Snapshot is an unobserved snapshot. It carries detached
// observations only, never authority or trusted owner-stop, recovery or
// reconnecting state.
type HealthQuery struct {
	Binding            connector.Binding
	ExpectedInstanceID string
	Snapshot           *domain.ConnectionHealthSnapshot
}

// HealthResult is a detached presentation value. Recent transport does not
// establish an attachment, owner-command success or permission to retry.
type HealthResult struct {
	State, Reason              string
	ObservedAtMillis           *uint64
	ValidUntilMillis           *uint64
	LastPollSuccessMillis      *uint64
	LastResponseAcceptedMillis *uint64
	NextRetryMillis            *uint64
	LocalReady                 bool
}

// Health reads the connection health of the current slot of exactly the given
// binding, or the negative owner-stopped health of the kept closed origin.
// Inherited host pipe only: it publishes no authority, renews no approval,
// verifies no connector and changes no state, unknown effect or lifetime. The
// current slot answers only while it is neither closing nor startup uncertain;
// the owner it reaches through its attachment makes the observation, under the
// admission. With no current slot only the original successful owner-stop
// Close can answer; see stoppedHealth.
func (s *Service[A]) Health(ctx context.Context, q HealthQuery) (*HealthResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	slot := s.current
	if slot == nil {
		return s.stoppedHealth(ctx, q)
	}
	if !slot.observable(q.Binding) {
		return nil, s.unavailable()
	}
	observed, err := s.observer.ObserveHealth(ctx, slot.attachment, client.ConnectorHealthQuery{ExpectedInstanceID: q.ExpectedInstanceID, Snapshot: q.Snapshot})
	if err != nil {
		return nil, err
	}
	return healthResultOf(observed), nil
}

// stoppedHealth answers for a Close that was an acknowledged owner stop. No
// detached snapshot, persisted status or public binding can create it: the
// kept origin must be unconsumed, owner-stopped and retired, the request must
// carry no snapshot and name the origin's binding and runtime, and the
// origin's recovery must be settled both before and after the owner's
// observation. A new Open retires the origin's owner stop, so a replaced
// slot never answers for its predecessor.
func (s *Service[A]) stoppedHealth(ctx context.Context, q HealthQuery) (*HealthResult, error) {
	if s.closed == nil {
		return nil, s.unavailable()
	}
	origin := *s.closed
	if origin.Consumed || !origin.OwnerStopped || !origin.Retired || q.Snapshot != nil || q.Binding != origin.Binding ||
		q.ExpectedInstanceID != origin.Binding.RuntimeID || s.recoveryDisposition(ctx, origin.Recovery(), false) != string(ledger.SettledLedger) {
		return nil, s.unavailable()
	}
	observed, err := s.observer.ObserveOwnerStoppedHealth(ctx, origin.Attachment, q.ExpectedInstanceID)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil || s.closed == nil || s.closed.sequence != origin.sequence || s.current != nil ||
		s.recoveryDisposition(ctx, origin.Recovery(), false) != string(ledger.SettledLedger) {
		return nil, s.unavailable()
	}
	return healthResultOf(observed), nil
}

func healthResultOf(h *client.ConnectorHealth) *HealthResult {
	return &HealthResult{State: h.State, Reason: h.Reason, ObservedAtMillis: h.ObservedAtMillis, ValidUntilMillis: h.ValidUntilMillis,
		LastPollSuccessMillis: h.LastPollSuccessMillis, LastResponseAcceptedMillis: h.LastResponseAcceptedMillis,
		NextRetryMillis: h.NextRetryMillis, LocalReady: h.LocalReady}
}

// observable reports that the slot may answer an observation naming binding:
// no Close has begun, its Open completed, and the binding is its own.
func (s *Slot[A]) observable(binding connector.Binding) bool {
	return !s.closing && !s.startupUncertain && s.opened.Endpoint.Binding == binding
}
