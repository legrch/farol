package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// RetireCheckCommand retires one original check after VERIFIED was durably
// published.
type RetireCheckCommand struct {
	ParentID string
	Scope    connector.Scope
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
	if slot == nil || slot.checkParentID != cmd.ParentID ||
		slot.opened.Endpoint.Binding.RuntimeID != cmd.Scope.RuntimeID ||
		slot.opened.Endpoint.Binding.BackendGeneration != cmd.Scope.BackendGeneration ||
		slot.expectedStatusCheckID != cmd.Scope.CheckID {
		return nil, s.unavailable()
	}
	slot.armStatusCheck("")
	slot.checkParentID, slot.checkScope = "", connector.Scope{}
	return &RetireCheckResult{}, nil
}
