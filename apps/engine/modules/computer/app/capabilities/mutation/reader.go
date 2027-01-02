package mutation

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Reader implements capability.SettingsEngine.
func (c *Capability) Reader(params capabilityport.ReaderParams) (repoport.SettingsObserver, error) {
	id := c.d.Identity.PublicationIdentity()
	selected := mutation.SettingsSelection{
		OperationID:        params.Operation,
		OwnerID:            id.OwnerID,
		ProfileID:          id.ProfileID,
		ComputerID:         id.ComputerID,
		ComputerGeneration: params.Generation,
	}
	reader, err := newOwnerObserver(selected, c.d.Writes.Repository)
	if err != nil {
		return nil, err
	}
	return reader, nil
}
