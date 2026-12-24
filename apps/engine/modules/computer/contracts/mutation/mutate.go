package mutation

import (
	"errors"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
)

// ConnectorFailure maps a connector mutation operation's error at the
// contract boundary: a marked boundary error is mapped as the engine's own
// errors are, an unsettled attempt keeps its marker around its mapped cause,
// and every other error passes unchanged.
func ConnectorFailure(err error) error {
	var unsettled *app.Unsettled
	if errors.As(err, &unsettled) {
		return &app.Unsettled{Cause: ConnectorFailure(unsettled.Cause)}
	}
	var marked *app.Boundary
	if errors.As(err, &marked) {
		return ownerBoundary(marked.Err)
	}
	return err
}

// Unsettled reports err an unsettled connector mutation: one whose engine
// was entered, so it may have admitted or executed its effect.
func Unsettled(err error) bool {
	var unsettled *app.Unsettled
	return errors.As(err, &unsettled)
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
		return nil, ConnectorFailure(err)
	}
	result, present := out.Answer()
	if !present {
		return nil, ConnectorFailure(nil)
	}
	return connectorResult(result)
}
