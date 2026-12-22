package mutation

import (
	"errors"
	"testing"

	app "github.com/legrch/farol/modules/computer/app/services/mutation"
	"github.com/legrch/farol/modules/computer/domain/authority"
)

func TestConnectorFailureMapsOnlyMarkedErrors(t *testing.T) {
	raw := errors.New("raw")
	denied := authority.Fail("AUTHORITY_PATH_DENIED", "task-grant")
	if ConnectorFailure(raw) != raw || ConnectorFailure(denied) != error(denied) || ConnectorFailure(nil) != nil {
		t.Fatal("an unmarked error was mapped")
	}
	var failure *Failure
	if !errors.As(ConnectorFailure(&app.Boundary{Err: denied}), &failure) || *failure != (Failure{Code: "AUTHORITY_PATH_DENIED", Source: "task-grant", Retry: "never"}) {
		t.Fatal("marked authority refusal")
	}
	if !errors.As(ConnectorFailure(&app.Boundary{}), &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || failure.Source != "operation-store" {
		t.Fatal("empty boundary is not unknown")
	}
	got := ConnectorFailure(&app.Unsettled{Cause: &app.Boundary{Err: denied}})
	var unsettled *app.Unsettled
	if !errors.As(got, &unsettled) || !errors.As(got, &failure) || failure.Code != "AUTHORITY_PATH_DENIED" {
		t.Fatal("unsettled attempt lost its marker or its mapped cause", got)
	}
}

func TestConnectorResultsMapTheirResponses(t *testing.T) {
	out, err := ConnectorMutate(&app.MutateResult{Response: &app.ConnectorResult{OperationID: "op", Phase: "completed"}}, nil)
	if err != nil || out.OperationID != "op" || out.Phase != "completed" {
		t.Fatal("mutate")
	}
	if out, err := ConnectorObserve(nil, &app.Boundary{}); out != nil || err == nil {
		t.Fatal("observe failure")
	}
	request := AppConnectorRequest(ConnectorRequest{WorkspaceID: "work", Operation: Remove{RelativePath: "x", ExpectedSHA256: "h"}})
	if request.WorkspaceID != "work" || request.Operation != (app.Remove{RelativePath: "x", ExpectedSHA256: "h"}) || AppConnectorObservation(ConnectorObservation{WorkspaceID: "w", RelativePath: "p"}) != (app.ConnectorObservation{WorkspaceID: "w", RelativePath: "p"}) {
		t.Fatal("request mapping")
	}
}

func TestUnsettledFindsTheMarkerAnywhereInTheChain(t *testing.T) {
	if Unsettled(nil) || Unsettled(errors.New("raw")) || Unsettled(&Failure{Code: "X"}) {
		t.Fatal("an error without the marker is unsettled")
	}
	if !Unsettled(&app.Unsettled{}) || !Unsettled(errors.Join(errors.New("raw"), &app.Unsettled{Cause: &Failure{Code: "X"}})) {
		t.Fatal("the marker was missed")
	}
}

// An absent result without an error stays an absent response, while a result
// without a response is an unknown outcome.
func TestConnectorResultsSeparateAbsentFromEmpty(t *testing.T) {
	if out, err := ConnectorMutate((*app.MutateResult)(nil), nil); out != nil || err != nil {
		t.Fatal("absent mutate", out, err)
	}
	if out, err := ConnectorObserve((*app.ObserveResult)(nil), nil); out != nil || err != nil {
		t.Fatal("absent observe", out, err)
	}
	unknown := func(out *ConnectorResponse, err error) {
		t.Helper()
		var failure *Failure
		if out != nil || !errors.As(err, &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || failure.Source != "operation-store" {
			t.Fatal("empty result is not unknown", out, err)
		}
	}
	unknown(ConnectorMutate(&app.MutateResult{}, nil))
	unknown(ConnectorObserve(&app.ObserveResult{}, nil))
}
