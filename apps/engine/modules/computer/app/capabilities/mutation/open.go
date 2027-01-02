package mutation

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Open implements capability.SettingsEngine.
func (c *Capability) Open(ctx context.Context, params capabilityport.SettingsOpenParams) (capabilityport.SettingsExecution, error) {
	id := c.d.Identity()
	selected := mutation.SettingsSelection{
		OperationID:        params.Operation,
		OwnerID:            id.OwnerID,
		ProfileID:          id.ProfileID,
		ComputerID:         id.ComputerID,
		ComputerGeneration: params.Generation,
	}
	current, err := c.d.Authority(ctx, params.Publication)
	if err != nil {
		return nil, err
	}
	service, err := newOwnerExecution(ctx, selected, current, c.d.Writes.Repository, c.d.Writes.Native, c.d.Writes.Digester, c.d.Gate(), c.clock())
	if err != nil {
		return nil, err
	}
	return service, nil
}
