package mutation

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// Observer implements capability.MutationEngine.
func (c *Capability) Observer(owner state.Owner, current capability.CurrentMutationObservation) (capability.MutationObserver, error) {
	reader, err := newConnectorObserver(owner, c.d.Writes.Repository, current)
	if err != nil {
		return nil, err
	}
	return reader, nil
}
