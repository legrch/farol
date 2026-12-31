package mutation

import (
	"context"
	"errors"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/pkg/envelope"
)

// errRequest is a request that the wire admits and the writes do not.
var errRequest = errors.New("invalid request of a connector write")

// explained is a refused write's error with what explains its code.
type explained struct {
	error
	reason func(code string) string
}

func (e *explained) Unwrap() error { return e.error }

func refusal(err error) (*envelope.Outcome, error) {
	if errors.Is(err, errRequest) {
		return envelope.InvalidRequest()
	}
	outcome, failed := mutationOutcome(err)
	var told *explained
	if errors.As(err, &told) {
		outcome = outcome.WithRefusalReason(told.reason)
	}
	return outcome, failed
}

// ended answers a call that ended before its method began: nothing was done.
func ended[Body any](*Body) error {
	return context.Canceled
}

// mutationOutcome is the outcome of a failed write. An attempt that did not
// settle is unknown whatever its cause says.
func mutationOutcome(err error) (*envelope.Outcome, error) {
	var unsettled *unsettledError
	if errors.As(err, &unsettled) {
		return &envelope.Outcome{Status: "unknown", Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"}, nil
	}
	return classifiedOutcome(err)
}

// classifiedOutcome maps one connector mutation error to its outcome. A
// mutation, workspace or authority failure keeps its code and is refused,
// except an unknown mutation outcome; any other error is returned unchanged.
func classifiedOutcome(err error) (*envelope.Outcome, error) {
	var mutation *mutationFailure
	var workspace *workspacedomain.Failure
	var policy *authority.Failure
	code := ""
	switch {
	case errors.As(err, &mutation):
		code = mutation.Code
	case errors.As(err, &workspace):
		code = workspace.Code
	case errors.As(err, &policy):
		code = policy.Code
	default:
		return nil, err
	}
	status := "refused"
	if code == "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
		status = "unknown"
	}
	return &envelope.Outcome{Status: status, Code: code}, nil
}

// unsettledError marks an attempt whose effect may have happened. Its cause is
// an error of this contract or of the workspace's.
type unsettledError struct{ Cause error }

func (*unsettledError) Error() string   { return "connector_mutation_unsettled" }
func (e *unsettledError) Unwrap() error { return e.Cause }

// An unmarked cause carries text alone. Its effect remains unknown.
type unknownCause string

func (e unknownCause) Error() string {
	return string(e)
}

// mutationFailure is a refused or unknown mutation as the adapter hands it on.
type mutationFailure struct{ Code, Source, Retry string }

func (f *mutationFailure) Error() string {
	return f.Code + " (" + f.Source + ")"
}

// boundary is an engine's error as the adapter hands it on.
func boundary(err error) error {
	code, source := state.Disclosed(err)
	return &mutationFailure{Code: code, Source: source, Retry: "never"}
}

// ProcessRetirement reports a failed process drain on the shared operation
// ledger. A missing terminal record cannot authorize a second attempt.
func ProcessRetirement() error {
	return boundary(nil)
}

// connectorFailure translates marked causes and strips private error types. An
// attempt that may have taken effect is told whatever else the error carries.
func connectorFailure(err error) error {
	if err == nil {
		return nil
	}
	var own *unsettledError
	if errors.As(err, &own) && own != nil {
		return own
	}
	var attempt *service.Unsettled
	if errors.As(err, &attempt) {
		if attempt == nil {
			return &unsettledError{}
		}
		return &unsettledError{Cause: connectorFailure(attempt.Cause)}
	}
	var marked *state.Boundary
	if errors.As(err, &marked) && marked != nil {
		return boundary(marked.Err)
	}
	// One error can carry failures from both contracts.
	var refusal *mutationFailure
	var space *workspacedomain.Failure
	switch mutated, worked := errors.As(err, &refusal) && refusal != nil, errors.As(err, &space) && space != nil; {
	case mutated && worked:
		return errors.Join(refusal, space)
	case mutated:
		return refusal
	case worked:
		return space
	}
	return unknownCause(err.Error())
}

// connectorAnswered is what one call of the operations tells: present is false
// for an absent result, which stays absent without an error.
func connectorAnswered(out *state.ConnectorOutcome, present bool, err error) (*state.ConnectorOutcome, error) {
	if err != nil {
		mapped := connectorFailure(err)
		// Admission can refuse a call before it enters the mutation engine.
		// Only a direct operation answer establishes that context.
		var policy *authority.Failure
		if _, unmarked := mapped.(unknownCause); unmarked && errors.As(err, &policy) && policy != nil {
			return nil, &mutationFailure{Code: policy.Code, Source: policy.Source, Retry: policy.Retry}
		}
		return nil, mapped
	}
	if !present {
		return nil, nil
	}
	if out == nil {
		return nil, boundary(nil)
	}
	return out, nil
}
