package connector

import (
	"context"

	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// checkedOver keeps what one check was over, from its preparation to its
// confirm, in memory alone: an engine that lost it records nothing. A later
// preparation replaces it.
type checkedOver struct {
	// turn guards the rest. It is held over no call to anybody.
	turn chan struct{}
	id   string
	over check.CheckedOver
}

func (c *checkedOver) keep(id string, over check.CheckedOver) {
	c.turn <- struct{}{}
	defer func() { <-c.turn }()
	c.id, c.over = id, over
}

func (c *checkedOver) of(id string) (check.CheckedOver, bool) {
	c.turn <- struct{}{}
	defer func() { <-c.turn }()
	return c.over, id != "" && c.id == id
}

func (c *checkedOver) drop(id string) {
	c.turn <- struct{}{}
	defer func() { <-c.turn }()
	if c.id == id {
		c.id, c.over = "", check.CheckedOver{}
	}
}

// freeze keeps what the prepared check id is over. held is the settings its
// folder was chosen from, nil where none are composed; without a saved runtime
// there is nothing to hold a proof against.
func (o *ConnectionCheckOwner) freeze(id string, held *check.Settings, selected ConnectionCheckSelection, native ConnectionCheckBinding) {
	if held == nil || held.Connector.Runtime == nil {
		return
	}
	scope := check.AppScope{TunnelID: selected.TunnelID, ConnectorGeneration: held.Connector.Generation,
		ComputerGeneration: held.Computer.Generation, RuntimeGeneration: held.Connector.Runtime.RuntimeGeneration,
		ChallengeSHA256: native.ChallengeDigest, BuildID: o.readiness.BuildID, AppName: selected.AppName}
	if folder := selected.WorkspaceID; folder != "" {
		scope.WorkspaceID = &folder
	}
	o.checked.keep(id, check.Over(*held, scope))
}

// record records the attachment of the verified check id, where the settings
// still are what it was over. It holds no lock of this service over the record.
func (o *ConnectionCheckOwner) record(ctx context.Context, id string) check.AttachmentRecord {
	if o.holds.ended(id) {
		return check.AttachmentChanged
	}
	over, ok := o.checked.of(id)
	if !ok || o.readiness.Attachments == nil {
		return check.AttachmentChanged
	}
	held, err := o.readiness.settings(ctx)
	if err != nil {
		return check.AttachmentChanged
	}
	switch over.Judge(held) {
	case check.StandingSelected:
		return o.readiness.Attachments.Attach(ctx, over.Scope)
	case check.StandingUnverified:
		return check.AttachmentUnverified
	}
	return check.AttachmentChanged
}
