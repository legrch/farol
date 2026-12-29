package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// ObserveVerificationQuery observes the current slot's verification state.
// Slot is the connector socket's own slot; it is nil for the trusted host
// observation, which observes whatever slot is current. Binding must equal
// the slot's binding.
type ObserveVerificationQuery struct {
	Slot    SlotHandle
	Binding wire.Binding
}

// ObserveVerificationResult is the disclosed state.
type ObserveVerificationResult struct {
	State wire.VerificationState
}

// ObserveVerification discloses the current slot's verification under one
// catalogue lease.
func (s *Service[A]) ObserveVerification(ctx context.Context, q ObserveVerificationQuery) (*ObserveVerificationResult, error) {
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
	lease, err := s.verifier.AdmitVerification(ctx, slot.attachment, true)
	if err != nil {
		return nil, err
	}
	state, err := s.disclose(ctx, slot, lease)
	if err != nil {
		return nil, err
	}
	return &ObserveVerificationResult{State: state}, nil
}
