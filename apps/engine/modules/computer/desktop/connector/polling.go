package connector

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

func pollingValue(value *string) (*uint64, error) {
	if value == nil {
		return nil, nil
	}
	number, err := strconv.ParseUint(*value, 10, 64)
	if err != nil {
		return nil, err
	}
	return &number, nil
}
func pollingDecimal(value *uint64) *string {
	if value == nil {
		return nil
	}
	text := strconv.FormatUint(*value, 10)
	return &text
}

// Inherited host pipe only. The external connector endpoint never receives
// this diagnostic input surface. It changes no journal, proof or lifetime.
func (a Session) pollingMethod() envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
		if request.OperationID != "" || ipc.ValidateJSON(request.Body) != nil || wire.Validate("ComputerConnectorPollingRequest", request.Body) != nil {
			return envelope.InvalidRequest()
		}
		var input wire.ComputerConnectorPollingRequest
		if json.Unmarshal(request.Body, &input) != nil {
			return envelope.InvalidRequest()
		}
		cycles, err := pollingValue(input.Samples.Cycles)
		if err != nil {
			return envelope.InvalidRequest()
		}
		errors, err := pollingValue(input.Samples.Errors)
		if err != nil {
			return envelope.InvalidRequest()
		}
		last, err := pollingValue(input.Samples.LastSuccessMillis)
		if err != nil {
			return envelope.InvalidRequest()
		}
		observed, err := a.Polling(ctx, session.PollingQuery{Binding: BindingFromWire(input.Binding), Cycles: cycles, Errors: errors, LastSuccessMillis: last})
		if err != nil {
			return envelope.Result(nil, err)
		}
		return envelope.Result(&wire.ComputerConnectorPollingState{Binding: input.Binding, State: observed.State, ObservedAtMillis: strconv.FormatUint(observed.ObservedAtMillis, 10), Cycles: pollingDecimal(observed.Cycles), Errors: pollingDecimal(observed.Errors), AgeSeconds: pollingDecimal(observed.AgeSeconds)}, nil)
	}}
}

// ObservePolling is the owner's polling observation of one slot.
func (c *Connector) ObservePolling(ctx context.Context, parts *Parts, query client.ConnectorPollingQuery) (*client.ConnectorPolling, error) {
	observed, err := parts.Owner.ObservePolling(ctx, connectorsvc.ObservePollingQuery{Cycles: query.Cycles, Errors: query.Errors, LastSuccessMillis: query.LastSuccessMillis})
	if err != nil {
		return nil, err
	}
	return &client.ConnectorPolling{State: string(observed.State), ObservedAtMillis: observed.ObservedAtMillis, Cycles: observed.Cycles, Errors: observed.Errors, AgeSeconds: observed.AgeSeconds}, nil
}
