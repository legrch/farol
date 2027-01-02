package root

import (
	connectorcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connector"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Owner builds the slot's participant owner over its guard. A refused launch
// writes nothing to the parts.
func (c *Capability[M]) Owner(params capabilityport.OwnerParams[*Parts[M]]) (capabilityport.ConnectorParticipant, error) {
	parts := params.Attachment
	launch := params.Launch

	owner, err := connectorcap.New(c.d.Gate.NewGuard(), c.d.Journal.ConnectorJournal(), parts.Guard, c.d.Clock.CurrentClock(), launch)
	if err != nil {
		return nil, err
	}
	parts.Owner = owner
	return owner, nil
}
