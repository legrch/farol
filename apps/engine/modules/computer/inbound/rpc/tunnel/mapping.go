package tunnel

import (
	"strconv"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"

	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// text is a string of a file or a process as a message holds it.
func text(held string) string {
	return strings.ToValidUTF8(held, "\uFFFD")
}

// optional is a text that is left out where it is empty.
func optional(held string) *string {
	if held == "" {
		return nil
	}
	held = text(held)
	return &held
}

// category is a text that is left out only where there is none.
func category(held *string) *string {
	if held == nil {
		return nil
	}
	spelled := text(*held)
	return &spelled
}

// status is an exit code, left out when there is none or it cannot be one.
func status(code *int) *int32 {
	if code == nil || int(int32(*code)) != *code {
		return nil
	}
	result := int32(*code)
	return &result
}

func httpStatus(value *uint64) *uint32 {
	if value == nil {
		return nil
	}
	result := uint32(*value)
	return &result
}

// seconds keeps nine decimals and no exponent, without trailing zeros.
func seconds(value float64) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(value, 'f', 9, 64), "0"), ".")
}

func state(seen tunnel.Snapshot) *computer.TunnelState {
	shown := &computer.TunnelState{
		Running:           seen.Running,
		Unresolved:        seen.Unresolved,
		RuntimeGeneration: optional(seen.RuntimeGeneration),
		Stops:             seen.Stops,
		Revision:          seen.Revision,
	}
	if exit := seen.Exit; exit != nil {
		shown.Exit = &computer.TunnelExit{
			Exited: exit.Exited,
			Code:   status(exit.Code),
			Signal: optional(exit.Signal),
		}
	}
	return shown
}

func done(end *tunnelsvc.Done) *computer.TunnelDone {
	if end == nil {
		return nil
	}
	return &computer.TunnelDone{
		Job:           end.Job,
		Status:        string(end.End),
		Code:          optional(end.Code),
		CanonicalPath: optional(end.Probed.Executable.Path),
		Sha256:        optional(end.Probed.Executable.SHA256),
		Version:       optional(end.Probed.Version),
	}
}

func report(told *tunnel.Report) *computer.TunnelReport {
	if told == nil {
		return nil
	}
	state := "observed"
	if told.Unknown {
		state = "outcome_unknown"
	}
	return &computer.TunnelReport{
		Source:            text(told.Source),
		Event:             text(told.Event),
		Code:              text(told.Code),
		State:             state,
		Phase:             text(told.Phase),
		RuntimeGeneration: text(told.RuntimeGeneration),
		ExitCode:          status(told.ExitCode),
		Signal:            optional(told.Signal),
		Forced:            told.Forced,
	}
}

func polling(read *tunnel.Polling) *computer.TunnelPolling {
	if read == nil {
		return nil
	}
	return &computer.TunnelPolling{
		RuntimeGeneration: text(read.RuntimeGeneration),
		Samples: &computer.ConnectorPollingSamples{
			Cycles:            read.Cycles,
			Errors:            read.Errors,
			LastSuccessMillis: read.LastSuccessMillis,
		},
	}
}

// health leaves out a snapshot the wire does not admit; the read then says only
// which instance it was for.
func health(read *tunnel.Health) *computer.TunnelHealth {
	if read == nil {
		return nil
	}
	answer := &computer.TunnelHealth{
		RuntimeGeneration:  text(read.RuntimeGeneration),
		ExpectedInstanceId: text(read.ExpectedInstanceID),
	}
	if read.Snapshot != nil {
		if shown := snapshot(read.Snapshot); admitted(shown) {
			answer.Snapshot = shown
		}
	}
	return answer
}

// admitted asks the wire about the message as the desktop would read it.
func admitted(shown *computer.ConnectorHealthSnapshot) bool {
	raw, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(shown)
	return err == nil && wire.Validate("ComputerConnectorHealthSnapshot", raw) == nil
}

func snapshot(read *connection.Sample) *computer.ConnectorHealthSnapshot {
	result := &computer.ConnectorHealthSnapshot{
		SnapshotAtMillis:       read.SnapshotAtMillis,
		RuntimeInstanceId:      text(read.RuntimeInstanceID),
		RuntimeStartedAtMillis: read.RuntimeStartedAtMillis,
		RuntimeLifecycle:       text(read.RuntimeLifecycle),
		RuntimeLimited:         read.RuntimeLimited,
		Live:                   read.Live,
		Ready:                  read.Ready,
		Truncated:              read.Truncated,
	}
	if poll := read.ControlPlane; poll != nil {
		result.ControlPlane = &computer.ConnectorControlHealth{
			Status:           text(poll.Status),
			State:            text(poll.State),
			Limited:          poll.Limited,
			ObservedAtMillis: poll.ObservedAtMillis,
		}
		if d := poll.Details; d != nil {
			result.ControlPlane.Details = &computer.ConnectorControlHealthDetails{
				LastAttemptMillis:     d.LastAttemptMillis,
				LastSuccessMillis:     d.LastSuccessMillis,
				LastErrorMillis:       d.LastErrorMillis,
				NextRetryMillis:       d.NextRetryMillis,
				ConsecutiveFailures:   d.ConsecutiveFailures,
				CurrentPollAgeSeconds: seconds(d.CurrentPollAgeSeconds),
				ConfiguredWaitSeconds: seconds(d.ConfiguredWaitSeconds),
				EffectiveWaitSeconds:  seconds(d.EffectiveWaitSeconds),
				DeadlineSeconds:       seconds(d.DeadlineSeconds),
				FailureCategory:       category(d.FailureCategory),
				HttpStatus:            httpStatus(d.HTTPStatus),
			}
		}
	}
	if delivery := read.ResponseDelivery; delivery != nil {
		result.ResponseDelivery = &computer.ConnectorDeliveryHealth{
			Status:           text(delivery.Status),
			State:            text(delivery.State),
			Limited:          delivery.Limited,
			ObservedAtMillis: delivery.ObservedAtMillis,
		}
		if d := delivery.Details; d != nil {
			result.ResponseDelivery.Details = &computer.ConnectorDeliveryHealthDetails{
				InProgress:          d.InProgress,
				Attempts:            d.Attempts,
				Retries:             d.Retries,
				Accepted:            d.Accepted,
				Completed:           d.Completed,
				TerminalFailures:    d.TerminalFailures,
				LastAcceptedMillis:  d.LastAcceptedMillis,
				LastCompletedMillis: d.LastCompletedMillis,
				LastFailureMillis:   d.LastFailureMillis,
				Disposition:         text(d.Disposition),
				FailureCategory:     category(d.FailureCategory),
				HttpStatus:          httpStatus(d.HTTPStatus),
			}
		}
	}
	return result
}
