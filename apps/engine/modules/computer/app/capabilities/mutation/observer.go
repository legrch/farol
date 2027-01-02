package mutation

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Observer implements capability.MutationEngine.
func (c *Capability) Observer(params capabilityport.MutationEngineObserverParams) (capabilityport.MutationObserver, error) {
	reader, err := newConnectorObserver(params.Owner, c.d.Writes.Repository, params.Current)
	if err != nil {
		return nil, err
	}
	return reader, nil
}
