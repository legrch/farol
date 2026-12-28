package tunnel

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The reads of a running tunnel in the shapes the desktop hands on to the
// connector's health and polling methods. Nothing is judged here.

func polling(read *client.TunnelPolling) *wire.ComputerTunnelPolling {
	if read == nil {
		return nil
	}
	return &wire.ComputerTunnelPolling{RuntimeGeneration: read.RuntimeGeneration, Samples: wire.ComputerConnectorPollingSamples{
		Cycles: optional(read.Cycles), Errors: optional(read.Errors), LastSuccessMillis: optional(read.LastSuccessMillis),
	}}
}

// health leaves out a snapshot the wire does not admit; the read then says only
// which instance it was for.
func health(read *client.TunnelHealth) *wire.ComputerTunnelHealth {
	if read == nil {
		return nil
	}
	answer := &wire.ComputerTunnelHealth{RuntimeGeneration: read.RuntimeGeneration, ExpectedInstanceId: read.ExpectedInstanceID}
	if read.Snapshot != nil {
		if shaped := snapshot(read.Snapshot); admitted(shaped) {
			answer.Snapshot = shaped
		}
	}
	return answer
}

func admitted(shaped *wire.ComputerConnectorHealthSnapshot) bool {
	raw, err := json.Marshal(shaped)
	return err == nil && wire.Validate("ComputerConnectorHealthSnapshot", raw) == nil
}

func decimal(value uint64) string { return strconv.FormatUint(value, 10) }

func optional(value *uint64) *string {
	if value == nil {
		return nil
	}
	return text(decimal(*value))
}

// seconds keeps nine decimals and no exponent, without trailing zeros.
func seconds(value float64) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(value, 'f', 9, 64), "0"), ".")
}

func httpStatus(value *uint64) *uint32 {
	if value == nil {
		return nil
	}
	result := uint32(*value)
	return &result
}

func snapshot(read *domain.ConnectionHealthSnapshot) *wire.ComputerConnectorHealthSnapshot {
	result := &wire.ComputerConnectorHealthSnapshot{
		SnapshotAtMillis: decimal(read.SnapshotAtMillis), RuntimeInstanceId: read.RuntimeInstanceID,
		RuntimeStartedAtMillis: decimal(read.RuntimeStartedAtMillis), RuntimeLifecycle: read.RuntimeLifecycle,
		RuntimeLimited: read.RuntimeLimited, Live: read.Live, Ready: read.Ready, Truncated: read.Truncated,
	}
	if poll := read.ControlPlane; poll != nil {
		result.ControlPlane = &wire.ComputerConnectorControlHealth{Status: poll.Status, State: poll.State, Limited: poll.Limited, ObservedAtMillis: optional(poll.ObservedAtMillis)}
		if d := poll.Details; d != nil {
			result.ControlPlane.Details = &wire.ComputerConnectorControlHealthDetails{
				LastAttemptMillis: optional(d.LastAttemptMillis), LastSuccessMillis: optional(d.LastSuccessMillis),
				LastErrorMillis: optional(d.LastErrorMillis), NextRetryMillis: optional(d.NextRetryMillis),
				ConsecutiveFailures: decimal(d.ConsecutiveFailures), CurrentPollAgeSeconds: seconds(d.CurrentPollAgeSeconds),
				ConfiguredWaitSeconds: seconds(d.ConfiguredWaitSeconds), EffectiveWaitSeconds: seconds(d.EffectiveWaitSeconds),
				DeadlineSeconds: seconds(d.DeadlineSeconds), FailureCategory: d.FailureCategory, HttpStatus: httpStatus(d.HTTPStatus),
			}
		}
	}
	if delivery := read.ResponseDelivery; delivery != nil {
		result.ResponseDelivery = &wire.ComputerConnectorDeliveryHealth{Status: delivery.Status, State: delivery.State, Limited: delivery.Limited, ObservedAtMillis: optional(delivery.ObservedAtMillis)}
		if d := delivery.Details; d != nil {
			result.ResponseDelivery.Details = &wire.ComputerConnectorDeliveryHealthDetails{
				InProgress: decimal(d.InProgress), Attempts: decimal(d.Attempts), Retries: decimal(d.Retries),
				Accepted: decimal(d.Accepted), Completed: decimal(d.Completed), TerminalFailures: decimal(d.TerminalFailures),
				LastAcceptedMillis: optional(d.LastAcceptedMillis), LastCompletedMillis: optional(d.LastCompletedMillis),
				LastFailureMillis: optional(d.LastFailureMillis), Disposition: d.Disposition,
				FailureCategory: d.FailureCategory, HttpStatus: httpStatus(d.HTTPStatus),
			}
		}
	}
	return result
}
