package mutation

import (
	"errors"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspace "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

// Only peer values can sit under the attempt marker.
type peerCause interface {
	error
	mutationCause()
}

func (*Failure) mutationCause()        {}
func (*UnsettledError) mutationCause() {}
func (unknownCause) mutationCause()    {}

// UnsettledError marks an attempt whose effect may have happened.
type UnsettledError struct{ Cause peerCause }

func (*UnsettledError) Error() string   { return "connector_mutation_unsettled" }
func (e *UnsettledError) Unwrap() error { return e.Cause }

// An unmarked cause carries text alone. Its effect remains unknown.
type unknownCause string

func (e unknownCause) Error() string { return string(e) }

// ConnectorFailure translates marked causes and strips private error types.
func ConnectorFailure(err error) error {
	if err == nil {
		return nil
	}
	var attempt *app.Unsettled
	if errors.As(err, &attempt) {
		if attempt == nil {
			return &UnsettledError{}
		}
		cause := ConnectorFailure(attempt.Cause)
		if cause == nil {
			return &UnsettledError{}
		}
		if mapped, ok := cause.(peerCause); ok {
			return &UnsettledError{Cause: mapped}
		}
		return &UnsettledError{Cause: unknownCause(cause.Error())}
	}
	var marked *app.Boundary
	if errors.As(err, &marked) {
		if marked == nil {
			return boundary(nil)
		}
		return boundary(marked.Err)
	}
	var own *UnsettledError
	if errors.As(err, &own) && own != nil {
		return own
	}
	// A self-test can report failures from both contracts in one error.
	var refusal *Failure
	var space *workspace.Failure
	if errors.As(err, &space) && space != nil {
		if errors.As(err, &refusal) && refusal != nil {
			return errors.Join(refusal, space)
		}
		return space
	}
	if errors.As(err, &refusal) {
		if refusal == nil {
			return unknownCause("mutation failure without a code")
		}
		return refusal
	}
	return unknownCause(err.Error())
}

// Unsettled recognizes the peer marker through wrappers.
func Unsettled(err error) bool {
	var attempt *UnsettledError
	return errors.As(err, &attempt)
}

// What this contract asks of one connector mutation: the command it fills and
// the result its operations answer with.
type (
	connectorCommand interface{ Select(string, app.Operation) }
	connectorAnswer  interface {
		Answer() (*app.ConnectorResult, bool)
	}
)

// FillConnectorCommand puts the request into command in the operations' terms.
func FillConnectorCommand(command connectorCommand, r ConnectorRequest) {
	command.Select(r.WorkspaceID, toAppOperation(r.Operation))
}

// ConnectorMutate maps one connector mutation at the contract boundary.
func ConnectorMutate(out connectorAnswer, err error) (*ConnectorResponse, error) {
	return connectorAnswered(out, err)
}

// ConnectorObserve maps one connector mutation observation at the contract
// boundary.
func ConnectorObserve(out connectorAnswer, err error) (*ConnectorResponse, error) {
	return connectorAnswered(out, err)
}

// An absent result without an error stays an absent response.
func connectorAnswered(out connectorAnswer, err error) (*ConnectorResponse, error) {
	if err != nil || out == nil {
		mapped := ConnectorFailure(err)
		// Admission can refuse a call before it enters the mutation engine.
		// Only a direct operation answer establishes that context.
		var policy *authority.Failure
		if _, unmarked := mapped.(unknownCause); unmarked && errors.As(err, &policy) && policy != nil {
			return nil, &Failure{Code: policy.Code, Source: policy.Source, Retry: policy.Retry}
		}
		return nil, mapped
	}
	result, present := out.Answer()
	if !present {
		return nil, ConnectorFailure(nil)
	}
	return connectorResult(result)
}
