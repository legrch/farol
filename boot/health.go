package boot

import (
	"context"

	"github.com/legrch/farol/modules/computer/app/port"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
)

// ObserveHealth is the owner's health observation of one slot.
func (s *computerConnector) ObserveHealth(ctx context.Context, parts *connectorParts, query port.ConnectorHealthQuery) (*port.ConnectorHealth, error) {
	observed, err := parts.owner.ObserveHealth(ctx, connectorsvc.ObserveHealthQuery{ExpectedInstanceID: query.ExpectedInstanceID, Snapshot: query.Snapshot})
	if err != nil {
		return nil, err
	}
	return connectordesktop.HealthOf(observed), nil
}

// ObserveOwnerStoppedHealth is the retired owner's negative observation of a
// closed slot. A closed origin whose attachment holds no owner is refused
// here, after the Service's first recovery read; it cannot occur in
// production, because only a Close that confirmed the owner's stop retires an
// origin. The earlier handler refused it before that read.
func (s *computerConnector) ObserveOwnerStoppedHealth(ctx context.Context, parts *connectorParts, expectedInstanceID string) (*port.ConnectorHealth, error) {
	if parts == nil || parts.owner == nil {
		return nil, computerUnavailable()
	}
	observed, err := parts.owner.ObserveOwnerStoppedHealth(ctx, expectedInstanceID)
	if err != nil {
		return nil, err
	}
	return connectordesktop.HealthOf(observed), nil
}
