package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/continuity"
)

// Continuity is the record of folder identity changes.
type Continuity struct{ Continuity *app.Service }

var _ capability.WorkspaceContinuity = Continuity{}

// Pending reports a change that still restricts or is still recorded. An
// unreadable record is pending.
func (c Continuity) Pending(ctx context.Context) (bool, error) {
	status, err := c.Continuity.Status(ctx, app.StatusQuery{})
	if err != nil {
		return true, err
	}
	return status.Restricted || status.PendingOperationID != nil, nil
}
