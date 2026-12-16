package mutation

import (
	"errors"

	app "github.com/legrch/farol/modules/computer/app/services/mutation"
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

// AppConnectorRequest is the request in the operations' terms.
func AppConnectorRequest(r ConnectorRequest) app.ConnectorRequest {
	return app.ConnectorRequest{WorkspaceID: r.WorkspaceID, Operation: toAppOperation(r.Operation)}
}

// AppConnectorObservation is the observation in the operations' terms.
func AppConnectorObservation(r ConnectorObservation) app.ConnectorObservation {
	return app.ConnectorObservation{WorkspaceID: r.WorkspaceID, RelativePath: r.RelativePath}
}

// ConnectorMutate maps one connector mutation at the contract boundary.
func ConnectorMutate(out *app.MutateResult, err error) (*ConnectorResponse, error) {
	if err != nil || out == nil {
		return nil, ConnectorFailure(err)
	}
	return connectorResult(out.Response)
}

// ConnectorObserve maps one connector mutation observation at the contract
// boundary.
func ConnectorObserve(out *app.ObserveResult, err error) (*ConnectorResponse, error) {
	if err != nil || out == nil {
		return nil, ConnectorFailure(err)
	}
	return connectorResult(out.Response)
}
