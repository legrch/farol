package workspace

import (
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// refusal is a call that ended before any disclosure, with the details the
// desktop shows. The shared mapping of pkg/envelope reads them.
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
func (o operation[Body, Out]) refuse(request *Body, code, source string) *refusal {
	data, _ := json.Marshal(o.refusal(request, &workspacedomain.Failure{Code: code, Source: source}))
	return &refusal{code: code, data: data}
}

// classified is the refusal the module itself decided, or nil when err is none
// or does not fit the wire.
func (o operation[Body, Out]) classified(request *Body, err error) *refusal {
	var decided *workspacedomain.Failure
	if !errors.As(err, &decided) || decided == nil || decided.Retry != "never" {
		return nil
	}
	data, err := json.Marshal(o.refusal(request, decided))
	if err != nil || wire.Validate("Computer"+o.name+"Refusal", data) != nil {
		return nil
	}
	return &refusal{code: decided.Code, data: data}
}
