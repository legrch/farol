package connector

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func (c *Capability) ObservePolling(ctx context.Context, query clientport.ConnectorPollingObservation) (*clientport.ConnectorPolling, error) {
	if ctx == nil {
		return nil, failure()
	}
	const maximum = uint64(9007199254740991)
	for _, value := range []*uint64{query.Cycles, query.Errors, query.LastSuccessMillis} {
		if value != nil && *value > maximum {
			return nil, failure()
		}
	}
	var result *clientport.ConnectorPolling
	err := c.withCurrent(ctx, func(binding *authority.Binding) error {
		if binding == nil {
			return failure()
		}
		now := c.clock.Now().UnixMilli()
		if ctx.Err() != nil || now <= 0 || uint64(now) > maximum {
			return failure()
		}
		state, age := connector.JudgePolling(query.LastSuccessMillis, uint64(now))
		result = &clientport.ConnectorPolling{
			State:            string(state),
			ObservedAtMillis: uint64(now),
			Cycles:           pollingCopy(query.Cycles),
			Errors:           pollingCopy(query.Errors),
			AgeSeconds:       age,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func pollingCopy(value *uint64) *uint64 {
	if value == nil {
		return nil
	}
	v := *value
	return &v
}

// ObservePolling is the owner's polling observation of one slot.
func (s Session[A]) ObservePolling(ctx context.Context, params clientport.ObservePollingParams[A]) (*clientport.ConnectorPolling, error) {
	attachment := params.Attachment
	query := params.Observation

	return s.owner(attachment).ObservePolling(ctx, query)
}
