package publication

import (
	"context"
	"time"
)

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
	active := s.activation.Active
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

// admissionLimit is how long DeactivateAfterAdmission waits for the gate.
const admissionLimit = 2 * time.Second
