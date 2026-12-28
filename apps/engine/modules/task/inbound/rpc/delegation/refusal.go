package delegation

import (
	"errors"

	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/pkg/envelope"
)

// Failure refuses a request that a composed turn could not serve. What refuses the
// composition of one is Task's own profile refusal instead.
type Failure struct{ Code string }

func (e *Failure) Error() string { return e.Code }

// refusalCode reads the code of either refusal: one of composition can reach a
// request, and the wire answers both by their code.
func refusalCode(err error) (string, bool) {
	var served *Failure
	if errors.As(err, &served) {
		return served.Code, true
	}
	var composed *profilesvc.Failure
	if errors.As(err, &composed) {
		return composed.Code, true
	}
	return "", false
}

// errRequest is a deadline that no effect can be asked with.
var errRequest = errors.New("task_request_invalid")

// refusal answers a failed call by the code of its refusal. It carries no data.
// Any other error, and an answer that the wire cannot carry, leave the outcome
// unknown.
func refusal(err error) (*envelope.Outcome, error) {
	if errors.Is(err, errRequest) {
		return envelope.InvalidRequest()
	}
	code, known := refusalCode(err)
	if !known {
		return nil, err
	}
	if len(code) == 0 || len(code) > 128 {
		code = "TASK_OUTCOME_UNKNOWN"
	}
	for _, r := range code {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			code = "TASK_OUTCOME_UNKNOWN"
			break
		}
	}
	status := "unknown"
	switch code {
	case "TASK_INPUT_INVALID", "TASK_IDENTITY_MISMATCH", "TASK_NOT_FOUND", "TASK_OPERATION_CONFLICT", "TASK_PROJECT_BUSY", "TASK_STATE_REFUSED", "TASK_RUNTIME_INPUT_INVALID", "TASK_RUNTIME_IDENTITY_MISMATCH":
		status = "refused"
	case "TASK_UNAVAILABLE", "TASK_CAPABILITY_UNAVAILABLE", "TASK_RUNTIME_UNAVAILABLE", "TASK_RUNTIME_OWNER_UNAVAILABLE", "TASK_RUNTIME_AUTHORITY_UNAVAILABLE", "TASK_RUNTIME_CODEX_ADAPTER_UNAVAILABLE", "TASK_RUNTIME_CLAUDE_SELECTION_UNAVAILABLE", "TASK_RUNTIME_COMPUTER_PROCESS_UNAVAILABLE", "TASK_RUNTIME_CLAUDE_HOST_UNAVAILABLE", "TASK_RUNTIME_RESERVATION_UNAVAILABLE", "TASK_RUNTIME_PROVIDER_UNAVAILABLE", "TASK_RUNTIME_CAPABILITY_UNAVAILABLE":
		status = "unavailable"
	}
	// Cancellation can follow a possible effect. It does not establish refusal.
	return &envelope.Outcome{Status: status, Code: code}, nil
}

// ended answers a call that ended before its method began.
func ended[Body any](*Body) error { return &Failure{Code: "TASK_REQUEST_CANCELLED"} }
