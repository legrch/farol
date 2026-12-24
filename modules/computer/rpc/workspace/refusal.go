package workspace

import (
	"encoding/json"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// refusal is a call that ended before any disclosure, with the details the
// desktop shows. The shared mapping of transport/desktop reads them.
type refusal struct {
	code string
	data json.RawMessage
}

func (r *refusal) Error() string                { return r.code }
func (r *refusal) Kind() failure.Kind           { return failure.Refused }
func (r *refusal) FailureCode() string          { return r.code }
func (r *refusal) FailureData() json.RawMessage { return r.data }

// refuse is a refusal this adapter decides. request is nil for a body that was
// not admitted, which is not repeated to its sender.
func refuse(request *wire.ComputerReadRequest, code, source string) *refusal {
	data, _ := json.Marshal(wire.ComputerReadRefusal{Request: request, Code: code, Source: source, Retry: "never"})
	return &refusal{code: code, data: data}
}

// classified is the refusal the module itself decided, or nil when err is none
// or does not fit the wire.
func classified(request *wire.ComputerReadRequest, err error) *refusal {
	var decided *workspacect.Failure
	if !errors.As(err, &decided) || decided == nil || decided.Retry != "never" {
		return nil
	}
	shown := wire.ComputerReadRefusal{Request: request, Code: decided.Code, Source: decided.Source, Retry: "never"}
	if decided.Code == "WORKSPACE_PATH_REFUSED" && decided.Source == "native-workspace" && workspacect.SafePathReason(decided.Stage, decided.Reason) {
		shown.Stage, shown.Reason = &decided.Stage, &decided.Reason
		if len(decided.DiagnosticBinding) == 64 {
			shown.DiagnosticBinding = &decided.DiagnosticBinding
		}
	}
	data, err := json.Marshal(shown)
	if err != nil || wire.Validate("ComputerReadRefusal", data) != nil {
		return nil
	}
	return &refusal{code: decided.Code, data: data}
}
