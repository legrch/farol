package process

import (
	"context"
	"errors"
	"fmt"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/pkg/envelope"
)

// errRequest is a request that the wire admits and the commands do not.
var errRequest = errors.New("invalid request of a connector command")

// errEnded is a call that ended before its method began. It is told from a
// method's own cancellation, which is an unknown outcome of a command.
var errEnded = fmt.Errorf("connector command ended before it began: %w", context.Canceled)

// ended answers such a call: nothing was done.
func ended[Body any](*Body) error {
	return errEnded
}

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
	return &processdomain.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Unknown: true}
}

// ProcessOutcome is the outcome of a failed command call. A process Failure
// keeps its code, status and native refusal reason; an authority refusal keeps
// its code; anything else is unknown.
func ProcessOutcome(err error) *envelope.Outcome {
	var local *processdomain.Failure
	if errors.As(err, &local) {
		status := "refused"
		if local.Unknown {
			status = "unknown"
		}
		return &envelope.Outcome{Status: status, Code: local.Code, NativeRefusalReason: nativeRefusalReason(local.Code, local.NativeRefusalReason)}
	}
	var denied *authority.Failure
	if errors.As(err, &denied) {
		return &envelope.Outcome{Status: "refused", Code: denied.Code}
	}
	return &envelope.Outcome{Status: "unknown", Code: "PROCESS_OUTCOME_UNKNOWN"}
}

// nativeRefusalReason maps only the native-refused public code. Unknown input
// is diagnostic unclassified, never a retry or outcome assertion.
func nativeRefusalReason(code string, reason processdomain.NativeRefusalReason) string {
	if code != "PROCESS_NATIVE_REFUSED" {
		return ""
	}
	return string(processdomain.ParseNativeRefusalReason(string(reason)))
}
