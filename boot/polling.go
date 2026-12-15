package boot

import (
	"context"
	"encoding/json"
	"strconv"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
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
func (s *computerConnector) pollingMethod() desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		if request.OperationID != "" || ipc.ValidateJSON(request.Body) != nil || wire.Validate("ComputerConnectorPollingRequest", request.Body) != nil {
			return desktop.InvalidRequest()
		}
		var input wire.ComputerConnectorPollingRequest
		if json.Unmarshal(request.Body, &input) != nil {
			return desktop.InvalidRequest()
		}
		cycles, err := pollingValue(input.Samples.Cycles)
		if err != nil {
			return desktop.InvalidRequest()
		}
		errors, err := pollingValue(input.Samples.Errors)
		if err != nil {
			return desktop.InvalidRequest()
		}
		last, err := pollingValue(input.Samples.LastSuccessMillis)
		if err != nil {
			return desktop.InvalidRequest()
		}
		scope, err := s.enter(ctx)
		if err != nil {
			return desktop.Result(nil, err)
		}
		defer scope.Leave()
		slot := scope.Current()
		if slot == nil || slot.Closing() || slot.StartupUncertain() || connectordesktop.BindingFromWire(input.Binding) != slot.Binding() {
			return desktop.Result(nil, workspacect.StoreUnavailable())
		}
		observed, err := slot.Attachment().owner.ObservePolling(ctx, connectorsvc.ObservePollingQuery{Cycles: cycles, Errors: errors, LastSuccessMillis: last})
		if err != nil {
			return desktop.Result(nil, err)
		}
		return desktop.Result(&wire.ComputerConnectorPollingState{Binding: input.Binding, State: string(observed.State), ObservedAtMillis: strconv.FormatUint(observed.ObservedAtMillis, 10), Cycles: pollingDecimal(observed.Cycles), Errors: pollingDecimal(observed.Errors), AgeSeconds: pollingDecimal(observed.AgeSeconds)}, nil)
	}}
}

// ObservePolling is the owner's polling observation of one slot.
func (s *computerConnector) ObservePolling(ctx context.Context, parts *connectorParts, query port.ConnectorPollingQuery) (*port.ConnectorPolling, error) {
	observed, err := parts.owner.ObservePolling(ctx, connectorsvc.ObservePollingQuery{Cycles: query.Cycles, Errors: query.Errors, LastSuccessMillis: query.LastSuccessMillis})
	if err != nil {
		return nil, err
	}
	return &port.ConnectorPolling{State: string(observed.State), ObservedAtMillis: observed.ObservedAtMillis, Cycles: observed.Cycles, Errors: observed.Errors, AgeSeconds: observed.AgeSeconds}, nil
}
