package connector

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// ObserveOwnerStoppedHealth reads only the original retired owner. Current
// consent, lifecycle cause and operation settlement are additionally fenced by
// root. This read has no journal IO and never enters positive WithCurrent.
func (c *Capability) ObserveOwnerStoppedHealth(ctx context.Context, expectedInstanceID string) (*clientport.ConnectorHealth, error) {
	if c == nil || ctx == nil || c.clock == nil || ctx.Err() != nil {
		return nil, failure()
	}
	c.gate.Lock()
	defer c.gate.Unlock()
	if ctx.Err() != nil || c.phase != withdrawn || !c.withdrawalConfirmed || !c.ownerStopConfirmed || expectedInstanceID != c.launch.Host.RuntimeID {
		return nil, failure()
	}
	now := c.clock.Now().UnixMilli()
	if ctx.Err() != nil || now <= 0 {
		return nil, failure()
	}
	observed := connection.ObserveOwnerStopped(uint64(now))
	if observed.State != connection.StateStopped {
		return nil, failure()
	}
	return &clientport.ConnectorHealth{
		State:            string(observed.State),
		Reason:           string(observed.Reason),
		ObservedAtMillis: healthCopyMillis(observed.ObservedAtMillis),
		ValidUntilMillis: healthCopyMillis(observed.ValidUntilMillis),
	}, nil
}

// ObserveOwnerStoppedHealth is the retired owner's negative observation of a
// closed slot. A closed origin whose attachment holds no owner is refused
// here, after the session's first recovery read; it cannot occur in
// production, because only a Close that confirmed the owner's stop retires an
// origin.
func (s Session[A]) ObserveOwnerStoppedHealth(ctx context.Context, params clientport.ObserveOwnerStoppedHealthParams[A]) (*clientport.ConnectorHealth, error) {
	attachment := params.Attachment
	expectedInstanceID := params.ExpectedInstanceID

	owner := s.owner(attachment)
	if owner == nil {
		return nil, workspace.Unavailable()
	}
	return owner.ObserveOwnerStoppedHealth(ctx, expectedInstanceID)
}
