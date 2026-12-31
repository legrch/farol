package root

import (
	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// Owner builds the slot's participant owner over its guard. A refused launch
// writes nothing to the parts.
func (c *Capability[M]) Owner(parts *Parts[M], launch repo.ConnectorLaunch) (capability.ConnectorParticipant, error) {
	owner, err := connectorcap.New(c.d.Gate(), c.d.Journal(), parts.Guard, c.d.Clock(), launch)
	if err != nil {
		return nil, err
	}
	parts.Owner = owner
	return owner, nil
}
