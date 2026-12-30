package mutation

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestBoundaryHidesUnclassifiedDiagnostics(t *testing.T) {
	var failure *Failure
	for _, err := range []error{nil, errors.New("private raw failure"), authority.Fail("PRIVATE_ERROR", "private-source")} {
		if !errors.As(boundary(err), &failure) || failure.Code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || failure.Source != "operation-store" || failure.Retry != "never" {
			t.Fatal("unclassified diagnostics exposed", failure)
		}
	}
	if !errors.As(boundary(authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")), &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || failure.Retry != "never" {
		t.Fatal("classified refusal lost", failure)
	}
}

func TestProcessRetirementLeavesAnUnknownOutcomeWithoutRetry(t *testing.T) {
	var failure *Failure
	if !errors.As(ProcessRetirement(), &failure) || *failure != (Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}) {
		t.Fatal(failure)
	}
}
