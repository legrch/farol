package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// ObserveVerification discloses the current slot's binding under one catalogue
// lease.
//
// An observation on the connector's own socket is ChatGPT calling Farol, so it
// is recorded as confirmed. The host's own observation says nothing of ChatGPT.
// The write takes the settings' locks, so it follows the admission, and it never
// changes the answer.
//
// named is the connector socket's own slot; it is nil for the trusted host
// observation, which observes whatever slot is current. binding must equal the
// slot's binding.
func (s *Capability[A]) ObserveVerification(ctx context.Context, named SlotHandle, binding wire.Binding) (wire.VerificationState, error) {
	var confirm func()
	if named != nil && s.confirmations != nil {
		confirm = s.confirmations.Prepare(ctx, binding.ConnectorGeneration)
	}
	result, err := s.observeVerification(ctx, named, binding)
	if err == nil && confirm != nil {
		confirm()
	}
	return result, err
}

func (s *Capability[A]) observeVerification(ctx context.Context, named SlotHandle, binding wire.Binding) (wire.VerificationState, error) {
	if err := s.enter(ctx); err != nil {
		return wire.VerificationState{}, err
	}
	defer s.admission.Leave()
	slot := s.current
	// A present current slot is compared with the handle by identity: a
	// socket stays bound to the slot that published it.
	if slot == nil || named != nil && SlotHandle(slot) != named || slot.closing || slot.startupUncertain ||
		binding != slot.opened.Endpoint.Binding || s.verifier == nil {
		return wire.VerificationState{}, s.unavailable()
	}
	lease, err := s.verifier.AdmitVerification(ctx, slot.attachment)
	if err != nil {
		return wire.VerificationState{}, err
	}
	state := wire.VerificationState{Binding: slot.opened.Endpoint.Binding}
	// One operation lease encloses the final disclosure.
	if err := lease.WithSnapshot(ctx, slot.opened.Execution.ParticipantID, func(authority.Snapshot) error {
		if !state.Valid() {
			return s.unavailable()
		}
		return nil
	}); err != nil {
		return wire.VerificationState{}, err
	}
	return state, nil
}
