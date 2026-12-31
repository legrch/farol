package mutation

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestConnectorFailureMapsKnownRefusalsAndIsolatesUnknownCauses(t *testing.T) {
	raw := errors.New("raw")
	denied := authority.Fail("AUTHORITY_PATH_DENIED", "task-grant")
	if ConnectorFailure(nil) != nil {
		t.Fatal("nil error mapped")
	}
	for _, cause := range []error{raw, denied, fmt.Errorf("outer: %w", denied), failure.New(failure.Refused, "unknown"), fmt.Errorf("outer: %w", raw)} {
		got := ConnectorFailure(cause)
		var refusal *Failure
		var internal *authority.Failure
		if got == nil || got.Error() != cause.Error() || errors.Is(got, cause) || errors.As(got, &internal) || errors.As(got, &refusal) || failure.Of(got) != failure.Unknown {
			t.Fatal("unmarked cause crossed the boundary or gained a classification", got)
		}
	}
	var admission *Failure
	var leakedPolicy *authority.Failure
	if _, got := ConnectorMutate(nil, denied); !errors.As(got, &admission) || admission.Code != denied.Code || admission.Source != denied.Source || admission.Retry != denied.Retry || errors.As(got, &leakedPolicy) || errors.Is(got, denied) {
		t.Fatal("admission refusal", got)
	}
	var failure *Failure
	if !errors.As(ConnectorFailure(&app.Boundary{Err: denied}), &failure) || *failure != (Failure{Code: "AUTHORITY_PATH_DENIED", Source: "task-grant", Retry: "never"}) {
		t.Fatal("marked authority refusal")
	}
	if !errors.As(ConnectorFailure(&app.Boundary{}), &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || failure.Source != "operation-store" {
		t.Fatal("empty boundary is not unknown")
	}
	got := ConnectorFailure(&app.Unsettled{Cause: &app.Boundary{Err: denied}})
	var unsettled *UnsettledError
	var leaked *app.Unsettled
	if errors.As(got, &leaked) {
		t.Fatal("application marker escaped")
	}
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
	var request app.ConnectorCommand
	FillConnectorCommand(&request, ConnectorRequest{WorkspaceID: "work", Operation: Remove{RelativePath: "x", ExpectedSHA256: "h"}})
	if request.WorkspaceID != "work" || request.Operation != (app.Remove{RelativePath: "x", ExpectedSHA256: "h"}) {
		t.Fatal("request mapping")
	}
}

// unsettled finds the marker as the adapters of the module do.
func unsettled(err error) bool {
	var attempt *UnsettledError
	return errors.As(err, &attempt)
}

func TestUnsettledFindsTheMarkerAnywhereInTheChain(t *testing.T) {
	if !unsettled(ConnectorFailure(&app.Unsettled{})) || !unsettled(errors.Join(errors.New("raw"), ConnectorFailure(&app.Unsettled{Cause: &Failure{Code: "X"}}))) {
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

func TestWrappedAttemptExposesOnlyItsPeerCause(t *testing.T) {
	raw := authority.Fail("AUTHORITY_PATH_DENIED", "task-grant")
	for _, cause := range []error{raw, &Failure{Code: "known"}} {
		_, err := ConnectorMutate(nil, fmt.Errorf("engine: %w", &app.Unsettled{Cause: cause}))
		wrapped := fmt.Errorf("caller: %w", err)
		var attempt *UnsettledError
		var internal *app.Unsettled
		var refusal *Failure
		if !unsettled(wrapped) || !errors.As(wrapped, &attempt) || errors.As(wrapped, &internal) || errors.Unwrap(attempt).Error() != cause.Error() || failure.Of(wrapped) != failure.Unknown {
			t.Fatal(wrapped)
		}
		_, known := cause.(*Failure)
		if errors.Is(wrapped, cause) != known || errors.As(wrapped, &refusal) != known {
			t.Fatal("wrong cause", wrapped)
		}
	}
}

func TestUnknownCauseKeepsTheAttemptUnknown(t *testing.T) {
	raw := failure.New(failure.Refused, "missing_mapping")
	got := ConnectorFailure(&app.Unsettled{Cause: raw})
	var refusal *Failure
	if !unsettled(got) || errors.As(got, &refusal) || failure.Of(got) != failure.Unknown || errors.Is(got, raw) || errors.Unwrap(got).Error() != raw.Error() {
		t.Fatal(got)
	}
}

func TestLateDisclosureCannotBecomeAnAdmissionRefusal(t *testing.T) {
	denied := authority.Fail("AUTHORITY_EXPIRED", "task-admission")
	_, err := ConnectorMutate(nil, &app.Unsettled{Cause: &app.Boundary{Err: denied}})
	var fact *Failure
	if !unsettled(err) || !errors.As(err, &fact) || fact.Code != denied.Code || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}
