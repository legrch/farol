package mutation

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Observer implements capability.MutationEngine.
func (c *Capability) Observer(owner mutation.Owner, current capabilityport.CurrentMutationObservation) (capabilityport.MutationObserver, error) {
	reader, err := newConnectorObserver(owner, c.d.Writes.Repository, current)
	if err != nil {
		return nil, err
	}
	return reader, nil
}
