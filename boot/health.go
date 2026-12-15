package boot

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strconv"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// Inherited host pipe only. Health observations do not publish authority, renew
// approval, verify a connector or change an unknown effect or its lifetime.
func (s *computerConnector) healthMethod() desktop.Method {
	return desktop.Method{Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		if request.OperationID != "" || ipc.ValidateJSON(request.Body) != nil || wire.Validate("ComputerConnectorHealthRequest", request.Body) != nil {
			return desktop.InvalidRequest()
		}
		var input wire.ComputerConnectorHealthRequest
		if json.Unmarshal(request.Body, &input) != nil {
			return desktop.InvalidRequest()
		}
		snapshot, err := healthSnapshot(input.Snapshot)
		if err != nil {
			return desktop.InvalidRequest()
		}
		scope, err := s.enter(ctx)
		if err != nil {
			return desktop.Result(nil, err)
		}
		defer scope.Leave()
		slot := scope.Current()
		if slot == nil {
			return s.ownerStoppedHealth(ctx, scope, input)
		}
		if slot.Closing() || slot.StartupUncertain() || connectordesktop.BindingFromWire(input.Binding) != slot.Binding() {
			return desktop.Result(nil, workspacect.StoreUnavailable())
		}
		observed, err := slot.Attachment().owner.ObserveHealth(ctx, connectorsvc.ObserveHealthQuery{
			ExpectedInstanceID: input.ExpectedInstanceId, Snapshot: snapshot,
		})
		if err != nil {
			return desktop.Result(nil, err)
		}
		var sampleAt *string
		if input.Snapshot != nil {
			sampleAt = healthString(input.Snapshot.SnapshotAtMillis)
		}
		return desktop.Result(&wire.ComputerConnectorHealthState{
			Binding: input.Binding, ExpectedInstanceId: input.ExpectedInstanceId, SampleAtMillis: sampleAt,
			State: observed.State, Reason: observed.Reason, LocalReady: observed.LocalReady,
			ObservedAtMillis:           pollingDecimal(observed.ObservedAtMillis),
			ValidUntilMillis:           pollingDecimal(observed.ValidUntilMillis),
			LastPollSuccessMillis:      pollingDecimal(observed.LastPollSuccessMillis),
			LastResponseAcceptedMillis: pollingDecimal(observed.LastResponseAcceptedMillis),
			NextRetryMillis:            pollingDecimal(observed.NextRetryMillis),
		}, nil)
	}}
}

type healthUintField struct {
	input  string
	output *uint64
}
type healthOptionalUintField struct {
	input  *string
	output **uint64
}
type healthSecondsField struct {
	input  string
	output *float64
}

// Map every supplied component before observation, including optional details
// that cannot contribute a positive result. A failed conversion drops the read.
func healthSnapshot(input *wire.ComputerConnectorHealthSnapshot) (*domain.ConnectionHealthSnapshot, error) {
	if input == nil {
		return nil, nil
	}
	result := &domain.ConnectionHealthSnapshot{
		RuntimeInstanceID: input.RuntimeInstanceId, RuntimeLifecycle: input.RuntimeLifecycle,
		RuntimeLimited: input.RuntimeLimited, Live: input.Live, Ready: input.Ready, Truncated: input.Truncated,
	}
	unsigned := []healthUintField{
		{input.SnapshotAtMillis, &result.SnapshotAtMillis},
		{input.RuntimeStartedAtMillis, &result.RuntimeStartedAtMillis},
	}
	var optional []healthOptionalUintField
	var seconds []healthSecondsField
	if value := input.ControlPlane; value != nil {
		poll := &domain.ControlPlaneHealth{Status: value.Status, State: value.State, Limited: value.Limited}
		result.ControlPlane = poll
		optional = append(optional, healthOptionalUintField{value.ObservedAtMillis, &poll.ObservedAtMillis})
		if value := value.Details; value != nil {
			details := &domain.ControlPlaneHealthDetails{
				FailureCategory: healthOptionalString(value.FailureCategory), HTTPStatus: healthHTTPStatus(value.HttpStatus),
			}
			poll.Details = details
			unsigned = append(unsigned, healthUintField{value.ConsecutiveFailures, &details.ConsecutiveFailures})
			optional = append(optional,
				healthOptionalUintField{value.LastAttemptMillis, &details.LastAttemptMillis},
				healthOptionalUintField{value.LastSuccessMillis, &details.LastSuccessMillis},
				healthOptionalUintField{value.LastErrorMillis, &details.LastErrorMillis},
				healthOptionalUintField{value.NextRetryMillis, &details.NextRetryMillis},
			)
			seconds = append(seconds,
				healthSecondsField{value.CurrentPollAgeSeconds, &details.CurrentPollAgeSeconds},
				healthSecondsField{value.ConfiguredWaitSeconds, &details.ConfiguredWaitSeconds},
				healthSecondsField{value.EffectiveWaitSeconds, &details.EffectiveWaitSeconds},
				healthSecondsField{value.DeadlineSeconds, &details.DeadlineSeconds},
			)
		}
	}
	if value := input.ResponseDelivery; value != nil {
		delivery := &domain.ResponseDeliveryHealth{Status: value.Status, State: value.State, Limited: value.Limited}
		result.ResponseDelivery = delivery
		optional = append(optional, healthOptionalUintField{value.ObservedAtMillis, &delivery.ObservedAtMillis})
		if value := value.Details; value != nil {
			details := &domain.ResponseDeliveryHealthDetails{
				Disposition: value.Disposition, FailureCategory: healthOptionalString(value.FailureCategory), HTTPStatus: healthHTTPStatus(value.HttpStatus),
			}
			delivery.Details = details
			unsigned = append(unsigned,
				healthUintField{value.InProgress, &details.InProgress},
				healthUintField{value.Attempts, &details.Attempts},
				healthUintField{value.Retries, &details.Retries},
				healthUintField{value.Accepted, &details.Accepted},
				healthUintField{value.Completed, &details.Completed},
				healthUintField{value.TerminalFailures, &details.TerminalFailures},
			)
			optional = append(optional,
				healthOptionalUintField{value.LastAcceptedMillis, &details.LastAcceptedMillis},
				healthOptionalUintField{value.LastCompletedMillis, &details.LastCompletedMillis},
				healthOptionalUintField{value.LastFailureMillis, &details.LastFailureMillis},
			)
		}
	}
	for _, field := range unsigned {
		value, err := strconv.ParseUint(field.input, 10, 64)
		if err != nil {
			return nil, err
		}
		*field.output = value
	}
	for _, field := range optional {
		value, err := pollingValue(field.input)
		if err != nil {
			return nil, err
		}
		*field.output = value
	}
	for _, field := range seconds {
		value, err := strconv.ParseFloat(field.input, 64)
		if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, errors.New("invalid connector health seconds")
		}
		*field.output = value
	}
	return result, nil
}

func healthString(value string) *string { return &value }
func healthOptionalString(value *string) *string {
	if value == nil {
		return nil
	}
	return healthString(*value)
}
func healthHTTPStatus(value *uint32) *uint64 {
	if value == nil {
		return nil
	}
	result := uint64(*value)
	return &result
}

// Caller holds the existing connector effect gate. Only the original successful
// owner-stop Close in this live backend can supply this negative observation.
// No detached snapshot, persisted status or public binding can create it.
func (s *computerConnector) ownerStoppedHealth(ctx context.Context, scope *connectorScope, input wire.ComputerConnectorHealthRequest) (*desktop.Outcome, error) {
	origin, kept := scope.Closed()
	if scope.Current() != nil || !kept || origin.Consumed || !origin.OwnerStopped || !origin.Retired || origin.Attachment == nil || origin.Attachment.owner == nil || input.Snapshot != nil || connectordesktop.BindingFromWire(input.Binding) != origin.Binding || input.ExpectedInstanceId != origin.Binding.RuntimeID || s.recoveryDisposition(ctx, origin.Recovery(), false) != "settled" {
		return desktop.Result(nil, workspacect.StoreUnavailable())
	}
	observed, err := origin.Attachment.owner.ObserveOwnerStoppedHealth(ctx, input.ExpectedInstanceId)
	if err != nil {
		return desktop.Result(nil, err)
	}
	if ctx.Err() != nil || !scope.SameClosed(origin) || scope.Current() != nil || s.recoveryDisposition(ctx, origin.Recovery(), false) != "settled" {
		return desktop.Result(nil, workspacect.StoreUnavailable())
	}
	return desktop.Result(&wire.ComputerConnectorHealthState{
		Binding: input.Binding, ExpectedInstanceId: input.ExpectedInstanceId,
		State: observed.State, Reason: observed.Reason, LocalReady: false,
		ObservedAtMillis: pollingDecimal(observed.ObservedAtMillis),
		ValidUntilMillis: pollingDecimal(observed.ValidUntilMillis),
	}, nil)
}

// ObserveHealth is the owner's health observation of one slot.
func (s *computerConnector) ObserveHealth(ctx context.Context, parts *connectorParts, query port.ConnectorHealthQuery) (*port.ConnectorHealth, error) {
	observed, err := parts.owner.ObserveHealth(ctx, connectorsvc.ObserveHealthQuery{ExpectedInstanceID: query.ExpectedInstanceID, Snapshot: query.Snapshot})
	if err != nil {
		return nil, err
	}
	return connectorHealthOf(observed), nil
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
	return connectorHealthOf(observed), nil
}

func connectorHealthOf(observed *connectorsvc.ObserveHealthResult) *port.ConnectorHealth {
	return &port.ConnectorHealth{State: observed.State, Reason: observed.Reason, LocalReady: observed.LocalReady,
		ObservedAtMillis: observed.ObservedAtMillis, ValidUntilMillis: observed.ValidUntilMillis,
		LastPollSuccessMillis: observed.LastPollSuccessMillis, LastResponseAcceptedMillis: observed.LastResponseAcceptedMillis,
		NextRetryMillis: observed.NextRetryMillis}
}
