package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// ObserveVerificationQuery observes the current slot's connection. Slot is the
// connector socket's own slot; it is nil for the trusted host observation, which
// observes whatever slot is current. Binding must equal the slot's binding.
type ObserveVerificationQuery struct {
	Slot    SlotHandle
	Binding wire.Binding
}

// ObserveVerificationResult is the disclosed state.
type ObserveVerificationResult struct {
	State wire.VerificationState
}

// ObserveVerification discloses the current slot's binding under one catalogue
// lease.
//
// An observation on the connector's own socket is ChatGPT calling Farol, so it
// is recorded as confirmed. The host's own observation says nothing of ChatGPT.
// The write takes the settings' locks, so it follows the admission, and it never
// changes the answer.
func (s *Service[A]) ObserveVerification(ctx context.Context, q ObserveVerificationQuery) (*ObserveVerificationResult, error) {
	var confirm func()
	if q.Slot != nil && s.confirmations != nil {
		confirm = s.confirmations.Prepare(ctx, q.Binding.ConnectorGeneration)
	}
	result, err := s.observeVerification(ctx, q)
	if err == nil && confirm != nil {
		confirm()
	}
	return result, err
}

func (s *Service[A]) observeVerification(ctx context.Context, q ObserveVerificationQuery) (*ObserveVerificationResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	slot := s.current
	// A present current slot is compared with the handle by identity: a
	// socket stays bound to the slot that published it.
	if slot == nil || q.Slot != nil && SlotHandle(slot) != q.Slot || slot.closing || slot.startupUncertain ||
		q.Binding != slot.opened.Endpoint.Binding || s.verifier == nil {
		return nil, s.unavailable()
	}
	lease, err := s.verifier.AdmitVerification(ctx, slot.attachment)
	if err != nil {
		return nil, err
	}
	state := wire.VerificationState{Binding: slot.opened.Endpoint.Binding}
	// One operation lease encloses the final disclosure.
	if err := lease.WithSnapshot(ctx, slot.opened.Execution.ParticipantID, func(port.AccessSnapshot) error {
		if !state.Valid() {
			return s.unavailable()
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return &ObserveVerificationResult{State: state}, nil
}
