package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Open implements capability.SettingsEngine.
func (c *Capability) Open(ctx context.Context, operation string, generation uint64, publication wire.Publication) (capability.SettingsExecution, error) {
	id := c.d.Identity()
	selected := state.SettingsSelection{OperationID: operation, OwnerID: id.OwnerID, ProfileID: id.ProfileID, ComputerID: id.ComputerID, ComputerGeneration: generation}
	current, err := c.d.Authority(ctx, publication)
	if err != nil {
		return nil, err
	}
	service, err := newOwnerExecution(ctx, selected, current, c.d.Writes.Repository, c.d.Writes.Native, c.d.Writes.Digester, c.d.Gate(), c.clock())
	if err != nil {
		return nil, err
	}
	return service, nil
}
