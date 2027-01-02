package mutation

import (
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// The connector mutation paths share this one mapping.
func TestMutationOutcomeTable(t *testing.T) {
	raw := errors.New("raw")
	for name, tc := range map[string]struct {
		err    error
		status string
		code   string
	}{
		"mutation": {&mutationFailure{
			Code:   "AUTHORITY_PATH_DENIED",
			Source: "task-grant",
		}, "refused", "AUTHORITY_PATH_DENIED"},
		"mutation-unknown": {&mutationFailure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"}, "unknown", "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"},
		"workspace":        {workspace.Unavailable(), "refused", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"authority":        {fmt.Errorf("wrapped: %w", authority.Fail("AUTHORITY_EXPIRED", "task-grant")), "refused", "AUTHORITY_EXPIRED"},
	} {
		out, err := classifiedOutcome(tc.err)
		if err != nil || out.Status != tc.status || out.Code != tc.code {
			t.Fatal(name, out, err)
		}
	}
	if out, err := classifiedOutcome(raw); out != nil || err != raw {
		t.Fatal("an unclassified error was mapped")
	}
}

func TestConnectorMutationOutcomeKeepsUnsettledUnknown(t *testing.T) {
	out, err := mutationOutcome(&unsettledError{Cause: &mutationFailure{Code: "AUTHORITY_PATH_DENIED"}})
	if err != nil || out.Status != "unknown" || out.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
		t.Fatal("unsettled attempt became a refusal", out, err)
	}
}

func TestRefusalTellsWhyAWriteWasRefused(t *testing.T) {
	why := func(code string) string { return "workspace_read_only" }
	out, err := refusal(&explained{&mutationFailure{Code: "AUTHORITY_PATH_DENIED"}, why})
	if err != nil || out.Status != "refused" || out.Code != "AUTHORITY_PATH_DENIED" || out.RefusalReason != "workspace_read_only" {
		t.Fatal(out, err)
	}
	// Only a refusal is explained, and an unclassified error stays one.
	out, err = refusal(&explained{&mutationFailure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"}, why})
	if err != nil || out.Status != "unknown" || out.RefusalReason != "" {
		t.Fatal(out, err)
	}
	raw := errors.New("raw")
	if out, err = refusal(&explained{raw, why}); out != nil || !errors.Is(err, raw) {
		t.Fatal(out, err)
	}
	if out, err = refusal(errRequest); err != nil || out.Code != "invalid_ingress_request" {
		t.Fatal(out, err)
	}
}

// What the desktop receives for each kind of error the operations answer with:
// the status, the code and the text of the error that the mapping hands on.
func TestConnectorFailureKeepsWhatTheDesktopReceives(t *testing.T) {
	denied := authority.Fail("AUTHORITY_PATH_DENIED", "task-grant")
	known := &mutationFailure{
		Code:   "AUTHORITY_PATH_DENIED",
		Source: "task-grant",
		Retry:  "never",
	}
	for name, tc := range map[string]struct {
		err    error
		status string
		code   string
		text   string
	}{
		"unsettled with a policy cause": {&mutationsvc.Unsettled{Cause: denied}, "unknown", "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "connector_mutation_unsettled"},
		"boundary":                      {&domain.MutationBoundary{Err: denied}, "refused", "AUTHORITY_PATH_DENIED", "AUTHORITY_PATH_DENIED (task-grant)"},
		"policy refusal of admission":   {authority.Fail("AUTHORITY_EXPIRED", "task-grant"), "refused", "AUTHORITY_EXPIRED", "AUTHORITY_EXPIRED (task-grant)"},
		"workspace":                     {workspace.Unavailable(), "refused", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", workspace.Unavailable().Error()},
		"both":                          {errors.Join(workspace.Unavailable(), known), "refused", "AUTHORITY_PATH_DENIED", known.Error() + "\n" + workspace.Unavailable().Error()},
		"unknown error":                 {errors.New("raw"), "", "", "raw"},
		"nil result":                    {nil, "unknown", "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "WORKSPACE_MUTATION_OUTCOME_UNKNOWN (operation-store)"},
	} {
		response, err := connectorAnswered(nil, true, tc.err)
		if response != nil || err == nil || err.Error() != tc.text {
			t.Fatal(name, response, err)
		}
		outcome, failed := refusal(err)
		if tc.status == "" {
			if outcome != nil || failed == nil || failed.Error() != tc.text {
				t.Fatal(name, outcome, failed)
			}
		} else if failed != nil || outcome.Status != tc.status || outcome.Code != tc.code {
			t.Fatal(name, outcome, failed)
		}
	}
	if response, err := connectorAnswered(nil, false, nil); response != nil || err != nil {
		t.Fatal("absent result", response, err)
	}
}

func TestAFailureSaysItsCodeAndItsSource(t *testing.T) {
	if got := (&mutationFailure{
		Code:   "AUTHORITY_PATH_DENIED",
		Source: "task-grant",
		Retry:  "never",
	}).Error(); got != "AUTHORITY_PATH_DENIED (task-grant)" {
		t.Fatal(got)
	}
}

func TestBoundaryHidesUnclassifiedDiagnostics(t *testing.T) {
	var mutationFail *mutationFailure
	for _, err := range []error{nil, errors.New("private raw failure"), authority.Fail("PRIVATE_ERROR", "private-source")} {
		if !errors.As(boundary(err), &mutationFail) || mutationFail.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || mutationFail.Source != "operation-store" || mutationFail.Retry != "never" {
			t.Fatal("unclassified diagnostics exposed", mutationFail)
		}
	}
	if !errors.As(boundary(authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")), &mutationFail) || mutationFail.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || mutationFail.Retry != "never" {
		t.Fatal("classified refusal lost", mutationFail)
	}
}

func TestProcessRetirementLeavesAnUnknownOutcomeWithoutRetry(t *testing.T) {
	var mutationFail *mutationFailure
	if !errors.As(mutation.ProcessRetirement(), &mutationFail) || *mutationFail != (mutationFailure{
		Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		Source: "operation-store",
		Retry:  "never",
	}) {
		t.Fatal(mutationFail)
	}
}

func TestConnectorFailureMapsKnownRefusalsAndIsolatesUnknownCauses(t *testing.T) {
	raw := errors.New("raw")
	denied := authority.Fail("AUTHORITY_PATH_DENIED", "task-grant")
	if connectorFailure(nil) != nil {
		t.Fatal("nil error mapped")
	}
	for _, cause := range []error{raw, denied, fmt.Errorf("outer: %w", denied), failure.New(failure.Refused, "unknown"), fmt.Errorf("outer: %w", raw)} {
		got := connectorFailure(cause)
		var refusal *mutationFailure
		var internal *domain.AuthorityFailure
		if got == nil || got.Error() != cause.Error() || errors.Is(got, cause) || errors.As(got, &internal) || errors.As(got, &refusal) || failure.Of(got) != failure.Unknown {
			t.Fatal("unmarked cause crossed the boundary or gained a classification", got)
		}
	}
	var admission *mutationFailure
	var leakedPolicy *domain.AuthorityFailure
	if _, got := connectorAnswered(nil, false, denied); !errors.As(got, &admission) || admission.Code != denied.Code || admission.Source != denied.Source || admission.Retry != denied.Retry || errors.As(got, &leakedPolicy) || errors.Is(got, denied) {
		t.Fatal("admission refusal", got)
	}
	var mutationFail *mutationFailure
	if !errors.As(connectorFailure(&domain.MutationBoundary{Err: denied}), &mutationFail) || *mutationFail != (mutationFailure{
		Code:   "AUTHORITY_PATH_DENIED",
		Source: "task-grant",
		Retry:  "never",
	}) {
		t.Fatal("marked authority refusal")
	}
	if !errors.As(connectorFailure(&domain.MutationBoundary{}), &mutationFail) || mutationFail.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || mutationFail.Source != "operation-store" {
		t.Fatal("empty boundary is not unknown")
	}
	got := connectorFailure(&mutationsvc.Unsettled{Cause: &domain.MutationBoundary{Err: denied}})
	var unsettled *unsettledError
	var leaked *mutationsvc.Unsettled
	if errors.As(got, &leaked) {
		t.Fatal("application marker escaped")
	}
	if !errors.As(got, &unsettled) || !errors.As(got, &mutationFail) || mutationFail.Code != "AUTHORITY_PATH_DENIED" {
		t.Fatal("unsettled attempt lost its marker or its mapped cause", got)
	}
}

func TestConnectorResultsMapTheirResponses(t *testing.T) {
	out, err := connectorAnswered(&mutation.ConnectorOutcome{Outcome: mutation.Outcome{
		OperationID: "op",
		Phase:       "completed",
	}}, true, nil)
	if err != nil || out.OperationID != "op" || out.Phase != "completed" {
		t.Fatal("mutate")
	}
	if out, err := connectorAnswered(nil, false, &domain.MutationBoundary{}); out != nil || err == nil {
		t.Fatal("observe failure")
	}
}

// unsettled finds the marker as the adapters of the module do.
func unsettled(err error) bool {
	var attempt *unsettledError
	return errors.As(err, &attempt)
}

func TestUnsettledFindsTheMarkerAnywhereInTheChain(t *testing.T) {
	if !unsettled(connectorFailure(&mutationsvc.Unsettled{})) || !unsettled(errors.Join(errors.New("raw"), connectorFailure(&mutationsvc.Unsettled{Cause: &mutationFailure{Code: "X"}}))) {
		t.Fatal("the marker was missed")
	}
}

// An absent result without an error stays an absent response, while a result
// without a response is an unknown outcome.
func TestConnectorResultsSeparateAbsentFromEmpty(t *testing.T) {
	if out, err := connectorAnswered(nil, false, nil); out != nil || err != nil {
		t.Fatal("absent result", out, err)
	}
	out, err := connectorAnswered(nil, true, nil)
	var mutationFail *mutationFailure
	if out != nil || !errors.As(err, &mutationFail) || mutationFail.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || mutationFail.Source != "operation-store" {
		t.Fatal("empty result is not unknown", out, err)
	}
}

func TestWrappedAttemptExposesOnlyItsPeerCause(t *testing.T) {
	raw := authority.Fail("AUTHORITY_PATH_DENIED", "task-grant")
	for _, cause := range []error{raw, &mutationFailure{Code: "known"}} {
		_, err := connectorAnswered(nil, false, fmt.Errorf("engine: %w", &mutationsvc.Unsettled{Cause: cause}))
		wrapped := fmt.Errorf("caller: %w", err)
		var attempt *unsettledError
		var internal *mutationsvc.Unsettled
		var refusal *mutationFailure
		if !unsettled(wrapped) || !errors.As(wrapped, &attempt) || errors.As(wrapped, &internal) || errors.Unwrap(attempt).Error() != cause.Error() || failure.Of(wrapped) != failure.Unknown {
			t.Fatal(wrapped)
		}
		_, known := cause.(*mutationFailure)
		if errors.Is(wrapped, cause) != known || errors.As(wrapped, &refusal) != known {
			t.Fatal("wrong cause", wrapped)
		}
	}
}

func TestUnknownCauseKeepsTheAttemptUnknown(t *testing.T) {
	raw := failure.New(failure.Refused, "missing_mapping")
	got := connectorFailure(&mutationsvc.Unsettled{Cause: raw})
	var refusal *mutationFailure
	if !unsettled(got) || errors.As(got, &refusal) || failure.Of(got) != failure.Unknown || errors.Is(got, raw) || errors.Unwrap(got).Error() != raw.Error() {
		t.Fatal(got)
	}
}

func TestLateDisclosureCannotBecomeAnAdmissionRefusal(t *testing.T) {
	denied := authority.Fail("AUTHORITY_EXPIRED", "task-admission")
	_, err := connectorAnswered(nil, false, &mutationsvc.Unsettled{Cause: &domain.MutationBoundary{Err: denied}})
	var fact *mutationFailure
	if !unsettled(err) || !errors.As(err, &fact) || fact.Code != denied.Code || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}

func TestConsumerFindsTheAttemptBeforeItsRefusal(t *testing.T) {
	cause := &mutationFailure{
		Code:   "AUTHORITY_PATH_DENIED",
		Source: "task-grant",
		Retry:  "never",
	}
	attempt := &unsettledError{Cause: cause}
	wrapped := fmt.Errorf("call: %w", connectorFailure(attempt))
	var marker *unsettledError
	var refusal *mutationFailure
	if !errors.As(wrapped, &marker) || !errors.Is(wrapped, attempt) ||
		!errors.As(wrapped, &refusal) || !errors.Is(wrapped, cause) || refusal != cause {
		t.Fatal(wrapped)
	}
}

func TestConnectorContractNilSuccessFailsClosed(t *testing.T) {
	response, err := connectorAnswered(nil, true, nil)
	var mutationFail *mutationFailure
	if response != nil || !errors.As(err, &mutationFail) || *mutationFail != (mutationFailure{
		Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		Source: "operation-store",
		Retry:  "never",
	}) {
		t.Fatal(response, err)
	}
}
