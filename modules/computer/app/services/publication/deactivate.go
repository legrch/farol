package publication

import (
	"context"
	"time"
)

// DeactivateCommand withdraws the fence under one operation ID.
type DeactivateCommand struct {
	OperationID string
}

// DeactivateResult is the new fence revision and the Store revision read
// after it.
type DeactivateResult struct {
	Fence, StoreRevision uint64
}

// Deactivate claims its operation ID, withdraws the fence and reads the
// Store revision. It never waits for the effects gate, so a withdrawal is
// never held back by publication or admission IO. A claim refusal, an
// exhausted fence or a Store failure is returned as is.
func (s *Service) Deactivate(ctx context.Context, cmd DeactivateCommand) (*DeactivateResult, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, s.unavailable()
	}
	if err := s.claims.Claim(cmd.OperationID); err != nil {
		return nil, err
	}
	fence, err := s.withdraw()
	if err != nil {
		return nil, err
	}
	status, err := s.store.Status(ctx)
	if err != nil {
		return nil, err
	}
	return &DeactivateResult{Fence: fence, StoreRevision: status.Revision}, nil
}

// admissionLimit is how long DeactivateAfterAdmission waits for the gate.
const admissionLimit = 2 * time.Second

// DeactivateAfterAdmissionCommand withdraws the fence under one operation ID.
type DeactivateAfterAdmissionCommand struct {
	OperationID string
}

// DeactivateAfterAdmissionResult is what that withdrawal read, as a
// DeactivateResult.
type DeactivateAfterAdmissionResult struct {
	Fence, StoreRevision uint64
}

// DeactivateAfterAdmission is Deactivate for a change of the settings document,
// which would otherwise cross the admission under way. Before anything it bars
// every reader, so waiting delays no revocation: a lease, a connector guard, a
// renewal, a new admission and an activation are refused from then on. Where the
// fence is not active it then waits for the effects gate up to admissionLimit,
// so that the admission which has claimed settles, and holds it over the
// withdrawal. It withdraws whatever happens. The caller does not hold that gate.
func (s *Service) DeactivateAfterAdmission(ctx context.Context, cmd DeactivateAfterAdmissionCommand) (*DeactivateAfterAdmissionResult, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, s.unavailable()
	}
	s.bar()
	s.fence.Lock()
	active := s.active
	s.fence.Unlock()
	if !active {
		limited, stop := s.bound(ctx, admissionLimit)
		defer stop()
		if s.enter(limited, s.effects, true) {
			defer s.effects.Unlock()
		}
	}
	// A caller that ended during the wait still owes the withdrawal.
	out, err := s.Deactivate(context.WithoutCancel(ctx), DeactivateCommand{OperationID: cmd.OperationID})
	if err != nil {
		return nil, err
	}
	return &DeactivateAfterAdmissionResult{Fence: out.Fence, StoreRevision: out.StoreRevision}, nil
}

// WithdrawCommand withdraws the fence without a claim.
type WithdrawCommand struct{}

// WithdrawResult is the new fence revision.
type WithdrawResult struct {
	Fence uint64
}

// Withdraw withdraws the fence without a claim, for shutdown. An exhausted
// fence refuses and stays withdrawn.
func (s *Service) Withdraw(_ context.Context, _ WithdrawCommand) (*WithdrawResult, error) {
	fence, err := s.withdraw()
	if err != nil {
		return nil, err
	}
	return &WithdrawResult{Fence: fence}, nil
}

// PoisonCommand marks the root unknown.
type PoisonCommand struct{}

// PoisonResult reports the poison.
type PoisonResult struct{}

// Poison withdraws the fence before any separate storage or Chat cleanup,
// then marks the root unknown. Unknown never permits a replay, a
// replacement route or a fresh journal in another root.
func (s *Service) Poison(_ context.Context, _ PoisonCommand) (*PoisonResult, error) {
	s.poison()
	return &PoisonResult{}, nil
}

func (s *Service) poison() {
	_, _ = s.withdraw()
	s.state.Lock()
	s.unknown = true
	s.state.Unlock()
}
