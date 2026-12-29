package session

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// RecordCheckSendCommand records that the Access Store durably recorded the
// browser's Send for one armed status check.
type RecordCheckSendCommand struct {
	ParentID string
	Scope    connector.Scope
}

// RecordCheckSendResult reports a recorded Send.
type RecordCheckSendResult struct{}

// RecordCheckSend opens the only window in which an argument-free status
// call may acknowledge the armed check: before it, such a call cannot be
// this check's prompt. A Bootstrap check has no status acknowledgement and
// records nothing, without the admission. The Send must name the armed
// parent and the exact scope the check was armed with, every field
// compared, so a Send of another slot's check never opens this window.
func (s *Service[A]) RecordCheckSend(ctx context.Context, cmd RecordCheckSendCommand) (*RecordCheckSendResult, error) {
	scope := cmd.Scope
	if scope.Mode != connector.Status {
		return &RecordCheckSendResult{}, nil
	}
	if !connector.ValidScope(scope) || scope.CheckID == "" || cmd.ParentID == "" {
		return nil, s.unavailable()
	}
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.admission.Leave()
	slot := s.current
	if slot == nil || slot.closing || slot.startupUncertain ||
		slot.checkParentID != cmd.ParentID || slot.expectedStatusCheckID != scope.CheckID ||
		slot.checkScope != scope {
		return nil, s.unavailable()
	}
	slot.statusSendRecorded = true
	return &RecordCheckSendResult{}, nil
}
