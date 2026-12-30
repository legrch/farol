package process

import (
	"context"
	"errors"
	"fmt"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	"github.com/legrch/farol/pkg/envelope"
)

// errRequest is a request that the wire admits and the commands do not.
var errRequest = errors.New("invalid request of a connector command")

// errEnded is a call that ended before its method began. It is told from a
// method's own cancellation, which is an unknown outcome of a command.
var errEnded = fmt.Errorf("connector command ended before it began: %w", context.Canceled)

// ended answers such a call: nothing was done.
func ended[Body any](*Body) error { return errEnded }

func refusal(err error) (*envelope.Outcome, error) {
	switch {
	case errors.Is(err, errRequest):
		return envelope.InvalidRequest()
	case errors.Is(err, errEnded):
		return nil, context.Canceled
	}
	return ProcessOutcome(err), nil
}

func unknown() error {
	return &processct.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Outcome: "outcome_unknown", Retry: "never"}
}

// ProcessOutcome is the outcome of a failed command call. A contract or process
// Failure keeps its code, status and native refusal reason; an authority refusal
// keeps its code; anything else is unknown.
func ProcessOutcome(err error) *envelope.Outcome {
	var failure *processct.Failure
	if errors.As(err, &failure) {
		status := "refused"
		if failure.Outcome == "outcome_unknown" {
			status = "unknown"
		}
		return &envelope.Outcome{Status: status, Code: failure.Code, NativeRefusalReason: processct.NativeRefusalReason(failure.Code, failure.NativeRefusalReason)}
	}
	var local *processdomain.Failure
	if errors.As(err, &local) {
		status := "refused"
		if local.Unknown {
			status = "unknown"
		}
		return &envelope.Outcome{Status: status, Code: local.Code, NativeRefusalReason: processct.NativeRefusalReason(local.Code, string(local.NativeRefusalReason))}
	}
	var denied *authority.Failure
	if errors.As(err, &denied) {
		return &envelope.Outcome{Status: "refused", Code: denied.Code}
	}
	return &envelope.Outcome{Status: "unknown", Code: "PROCESS_OUTCOME_UNKNOWN"}
}
