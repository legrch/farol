package session

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// HealthResult is a detached presentation value. Recent transport does not
// establish an attachment, owner-command success or permission to retry.
type HealthResult struct {
	State                      string
	Reason                     string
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
//
// The caller has already validated the request's wire shape and converted its
// snapshot; a nil snapshot is an unobserved snapshot. It carries detached
// observations only, never authority or trusted owner-stop, recovery or
// reconnecting state.
func (s *Capability[A]) Health(ctx context.Context, binding identity.Binding, expectedInstanceID string, snapshot *connection.Sample) (*HealthResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	slot := s.current
	if slot == nil {
		return s.stoppedHealth(ctx, binding, expectedInstanceID, snapshot)
	}
	if !slot.observable(binding) {
		return nil, workspace.Unavailable()
	}
	observed, err := s.observer.ObserveHealth(ctx, clientport.ObserveHealthParams[A]{
		Attachment: slot.attachment,
		Observation: clientport.ConnectorHealthObservation{
			ExpectedInstanceID: expectedInstanceID,
			Snapshot:           snapshot,
		},
	})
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
func (s *Capability[A]) stoppedHealth(ctx context.Context, binding identity.Binding, expectedInstanceID string, snapshot *connection.Sample) (*HealthResult, error) {
	if s.closed == nil {
		return nil, workspace.Unavailable()
	}
	origin := *s.closed
	if origin.consumed || !origin.ownerStopped || !origin.retired || snapshot != nil || binding != origin.binding ||
		expectedInstanceID != origin.binding.RuntimeID || s.recoveryDisposition(ctx, origin.recovery(), false) != string(ledger.SettledLedger) {
		return nil, workspace.Unavailable()
	}
	observed, err := s.observer.ObserveOwnerStoppedHealth(ctx, clientport.ObserveOwnerStoppedHealthParams[A]{
		Attachment:         origin.attachment,
		ExpectedInstanceID: expectedInstanceID,
	})
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil || s.closed == nil || s.closed.sequence != origin.sequence || s.current != nil ||
		s.recoveryDisposition(ctx, origin.recovery(), false) != string(ledger.SettledLedger) {
		return nil, workspace.Unavailable()
	}
	return healthResultOf(observed), nil
}

func healthResultOf(h *clientport.ConnectorHealth) *HealthResult {
	return &HealthResult{
		State:                      h.State,
		Reason:                     h.Reason,
		ObservedAtMillis:           h.ObservedAtMillis,
		ValidUntilMillis:           h.ValidUntilMillis,
		LastPollSuccessMillis:      h.LastPollSuccessMillis,
		LastResponseAcceptedMillis: h.LastResponseAcceptedMillis,
		NextRetryMillis:            h.NextRetryMillis,
		LocalReady:                 h.LocalReady,
	}
}
