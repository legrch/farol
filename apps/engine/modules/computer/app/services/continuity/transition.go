package continuity

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Transitions are the recorded changes of a folder's identity as the owner of the
// authority asks about them.
type Transitions struct{ Continuity *Service }

var _ capability.WorkspaceContinuity = Transitions{}

// Pending reports a change that still restricts or is still recorded. An
// unreadable record is pending.
func (t Transitions) Pending(ctx context.Context) (bool, error) {
	status, err := t.Continuity.Status(ctx, StatusQuery{})
	if err != nil {
		return true, err
	}
	return status.Restricted || status.PendingOperationID != nil, nil
}
