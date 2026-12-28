package connector

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
)

// HealthOf is the owner's health observation as the session service's
// detached value.
func HealthOf(observed *connectorsvc.ObserveHealthResult) *client.ConnectorHealth {
	return &client.ConnectorHealth{State: observed.State, Reason: observed.Reason, LocalReady: observed.LocalReady,
		ObservedAtMillis: observed.ObservedAtMillis, ValidUntilMillis: observed.ValidUntilMillis,
		LastPollSuccessMillis: observed.LastPollSuccessMillis, LastResponseAcceptedMillis: observed.LastResponseAcceptedMillis,
		NextRetryMillis: observed.NextRetryMillis}
}

// ObserveHealth is the owner's health observation of one slot.
func (c *Connector) ObserveHealth(ctx context.Context, parts *Parts, query client.ConnectorHealthQuery) (*client.ConnectorHealth, error) {
	observed, err := parts.Owner.ObserveHealth(ctx, connectorsvc.ObserveHealthQuery{ExpectedInstanceID: query.ExpectedInstanceID, Snapshot: query.Snapshot})
	if err != nil {
		return nil, err
	}
	return HealthOf(observed), nil
}

// ObserveOwnerStoppedHealth is the retired owner's negative observation of a
// closed slot. A closed origin whose attachment holds no owner is refused
// here, after the Service's first recovery read; it cannot occur in
// production, because only a Close that confirmed the owner's stop retires an
// origin.
func (c *Connector) ObserveOwnerStoppedHealth(ctx context.Context, parts *Parts, expectedInstanceID string) (*client.ConnectorHealth, error) {
	if parts == nil || parts.Owner == nil {
		return nil, workspacect.StoreUnavailable()
	}
	observed, err := parts.Owner.ObserveOwnerStoppedHealth(ctx, connectorsvc.ObserveOwnerStoppedHealthQuery{ExpectedInstanceID: expectedInstanceID})
	if err != nil {
		return nil, err
	}
	return HealthOf((*connectorsvc.ObserveHealthResult)(observed)), nil
}

// ObservePolling is the owner's polling observation of one slot.
func (c *Connector) ObservePolling(ctx context.Context, parts *Parts, query client.ConnectorPollingQuery) (*client.ConnectorPolling, error) {
	observed, err := parts.Owner.ObservePolling(ctx, connectorsvc.ObservePollingQuery{Cycles: query.Cycles, Errors: query.Errors, LastSuccessMillis: query.LastSuccessMillis})
	if err != nil {
		return nil, err
	}
	return &client.ConnectorPolling{State: string(observed.State), ObservedAtMillis: observed.ObservedAtMillis, Cycles: observed.Cycles, Errors: observed.Errors, AgeSeconds: observed.AgeSeconds}, nil
}
