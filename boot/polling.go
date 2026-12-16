package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
)

// ObservePolling is the owner's polling observation of one slot.
func (s *computerConnector) ObservePolling(ctx context.Context, parts *connectorParts, query port.ConnectorPollingQuery) (*port.ConnectorPolling, error) {
	observed, err := parts.owner.ObservePolling(ctx, connectorsvc.ObservePollingQuery{Cycles: query.Cycles, Errors: query.Errors, LastSuccessMillis: query.LastSuccessMillis})
	if err != nil {
		return nil, err
	}
	return &port.ConnectorPolling{State: string(observed.State), ObservedAtMillis: observed.ObservedAtMillis, Cycles: observed.Cycles, Errors: observed.Errors, AgeSeconds: observed.AgeSeconds}, nil
}
