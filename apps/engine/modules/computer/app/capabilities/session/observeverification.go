package session

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// ObserveVerification discloses the current slot's binding under one catalogue
// lease.
//
// Only an observation on ChatGPT's own socket confirms its call to Farol.
// The trusted host and other clients disclose the binding without confirming.
// The write takes the settings' locks, so it follows the admission, and it never
// changes the answer.
//
// named is the connector socket's own slot; it is nil for the trusted host
// observation, which observes whatever slot is current. binding must equal the
// slot's binding.
func (s *Capability[A]) ObserveVerification(ctx context.Context, named SlotHandle, binding identity.Binding) (identity.VerificationState, error) {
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

func (s *Capability[A]) observeVerification(ctx context.Context, named SlotHandle, binding identity.Binding) (identity.VerificationState, error) {
	if err := s.enter(ctx); err != nil {
		return identity.VerificationState{}, err
	}
	defer s.admission.Leave()
	slot := s.current
	// A present current slot is compared with the handle by identity: a
	// socket stays bound to the slot that published it.
	if slot == nil || named != nil && SlotHandle(slot) != named || slot.closing || slot.startupUncertain ||
		binding != slot.opened.Endpoint.Binding || s.verifier == nil {
		return identity.VerificationState{}, workspace.Unavailable()
	}
	lease, err := s.verifier.AdmitVerification(ctx, slot.attachment)
	if err != nil {
		return identity.VerificationState{}, err
	}
	state := identity.VerificationState{Binding: slot.opened.Endpoint.Binding}
	// One operation lease encloses the final disclosure.
	if err := lease.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: slot.opened.Execution.ParticipantID,
		Inspect: func(authority.Snapshot) error {
			if !state.Valid() {
				return workspace.Unavailable()
			}
			return nil
		},
	}); err != nil {
		return identity.VerificationState{}, err
	}
	return state, nil
}
