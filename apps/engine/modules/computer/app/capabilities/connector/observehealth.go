package connector

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

func (c *Capability) ObserveHealth(ctx context.Context, query clientport.ConnectorHealthObservation) (*clientport.ConnectorHealth, error) {
	if ctx == nil || c == nil || c.clock == nil {
		return nil, failure()
	}
	var result *clientport.ConnectorHealth
	err := c.withCurrent(ctx, func(binding *authority.Binding) error {
		if binding == nil {
			return failure()
		}
		now := c.clock.Now().UnixMilli()
		if ctx.Err() != nil || now <= 0 || uint64(now) > 1<<53-1 {
			return failure()
		}
		observed := connection.Observe(connection.Facts{
			NowMillis:          uint64(now),
			Current:            true,
			ExpectedInstanceID: query.ExpectedInstanceID,
		}, query.Snapshot)
		result = &clientport.ConnectorHealth{
			State:                      string(observed.State),
			Reason:                     string(observed.Reason),
			LocalReady:                 observed.LocalReady,
			ObservedAtMillis:           healthCopyMillis(observed.ObservedAtMillis),
			ValidUntilMillis:           healthCopyMillis(observed.ValidUntilMillis),
			LastPollSuccessMillis:      healthCopyMillis(observed.LastPollSuccessMillis),
			LastResponseAcceptedMillis: healthCopyMillis(observed.LastResponseAcceptedMillis),
			NextRetryMillis:            healthCopyMillis(observed.NextRetryMillis),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ObserveHealth is the owner's health observation of one slot.
func (s Session[A]) ObserveHealth(ctx context.Context, params clientport.ObserveHealthParams[A]) (*clientport.ConnectorHealth, error) {
	attachment := params.Attachment
	query := params.Observation

	return s.owner(attachment).ObserveHealth(ctx, query)
}
