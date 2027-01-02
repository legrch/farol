package root

import (
	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Owner builds the slot's participant owner over its guard. A refused launch
// writes nothing to the parts.
func (c *Capability[M]) Owner(parts *Parts[M], launch capabilityport.ConnectorLaunch) (capabilityport.ConnectorParticipant, error) {
	owner, err := connectorcap.New(c.d.Gate(), c.d.Journal(), parts.Guard, c.d.Clock(), launch)
	if err != nil {
		return nil, err
	}
	parts.Owner = owner
	return owner, nil
}
