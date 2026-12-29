package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
)

// RetireCheckCommand retires one original check after VERIFIED was durably
// published.
type RetireCheckCommand struct {
	ParentID string
	Scope    check.Scope
}

// RetireCheckResult reports a retired check.
type RetireCheckResult struct{}

// RetireCheck is the trusted application owner's callback after VERIFIED
// was durably published. No socket, observation, timeout or UNKNOWN path can
// retire this expectation. The request is looked at only under the
// admission.
func (s *Service[A]) RetireCheck(ctx context.Context, cmd RetireCheckCommand) (*RetireCheckResult, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	slot := s.current
	// A closing or uncertain slot retires too, and only the runtime and
	// backend generation of the binding are compared.
	if slot == nil || !slot.armed.Retire(cmd.ParentID, cmd.Scope, slot.opened.Endpoint.Binding) {
		return nil, s.unavailable()
	}
	return &RetireCheckResult{}, nil
}
