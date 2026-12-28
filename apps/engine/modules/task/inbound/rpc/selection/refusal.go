package selection

import (
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	"github.com/legrch/farol/pkg/envelope"
)

// refusal answers a failed read. It carries no data. An error that has no code
// here, and an answer that the wire cannot carry, leave the outcome unknown.
func refusal(err error) (*envelope.Outcome, error) {
	code := thread.Classify(err).Code
	status := "unknown"
	switch code {
	case "TASK_INPUT_INVALID", "TASK_IDENTITY_MISMATCH", "TASK_STATE_REFUSED":
		status = "refused"
	case "TASK_UNAVAILABLE":
		status = "unavailable"
	case "TASK_REQUEST_CANCELLED", "TASK_OBSERVATION_UNKNOWN":
	default:
		code = "TASK_OBSERVATION_UNKNOWN"
	}
	return &envelope.Outcome{Status: status, Code: code}, nil
}
