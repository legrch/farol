package mutation

import (
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Reader implements capability.SettingsEngine.
func (c *Capability) Reader(operation string, generation uint64) (repoport.SettingsObserver, error) {
	id := c.d.Identity()
	selected := mutation.SettingsSelection{
		OperationID:        operation,
		OwnerID:            id.OwnerID,
		ProfileID:          id.ProfileID,
		ComputerID:         id.ComputerID,
		ComputerGeneration: generation,
	}
	reader, err := newOwnerObserver(selected, c.d.Writes.Repository)
	if err != nil {
		return nil, err
	}
	return reader, nil
}
