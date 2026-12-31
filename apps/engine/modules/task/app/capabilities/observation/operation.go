package observation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Operation is Find for an operation.
func (c *Capability) Operation(ctx context.Context, grant *capability.HandoffGrant, operationID string) (*repo.OperationRecord, error) {
	if !task.ID(operationID) {
		return nil, domain.ErrInvalid
	}
	found, err := c.d.Journal.Lookup(ctx, operationID)
	if err != nil {
		return nil, domain.ErrUnknown
	}
	if found == nil || !c.visible(grant, found.Intent.Binding, found.Intent.Parent, found.Intent.Admission) {
		return nil, task.Absent(c.d.Journal.Fenced())
	}
	return found, nil
}
