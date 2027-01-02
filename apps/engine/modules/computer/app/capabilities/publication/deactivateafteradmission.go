package publication

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// DeactivateAfterAdmission is Deactivate for a change of the settings document,
// which would otherwise cross the admission under way. Before anything it bars
// every reader, so waiting delays no revocation: a lease, a connector guard, a
// renewal, a new admission and an activation are refused from then on. Where the
// fence is not active it then waits for the effects gate up to admissionLimit,
// so that the admission which has claimed settles, and holds it over the
// withdrawal. It withdraws whatever happens. The caller does not hold that gate.
func (s *Capability) DeactivateAfterAdmission(ctx context.Context, operation string) (*capabilityport.DeactivateAfterAdmissionResult, error) {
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
	fence, revision, err := s.Deactivate(context.WithoutCancel(ctx), operation)
	if err != nil {
		return nil, err
	}
	return &capabilityport.DeactivateAfterAdmissionResult{
		Fence:    fence,
		Revision: revision,
	}, nil
}

// bar makes every reader refuse at once, while the fence stays where an
// admission under way started from.
func (s *Capability) bar() {
	s.fence.Lock()
	defer s.fence.Unlock()
	s.state.Lock()
	defer s.state.Unlock()
	s.activation.Bar()
	s.notify()
	s.admissionBarred = true
}

// admissionLimit is how long a withdrawal waits for the gate.
const admissionLimit = 2 * time.Second
