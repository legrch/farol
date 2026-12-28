package mutation

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestDisclosedHidesUnclassifiedDiagnostics(t *testing.T) {
	var typedNil *authority.Failure
	for _, err := range []error{nil, typedNil, errors.New("private raw failure"), errors.New("private detail"),
		authority.Fail("PRIVATE_ERROR", "private-source"), authority.Fail("PRIVATE_ERROR", "authority-store"),
		authority.Fail("AUTHORITY_EXPIRED", "private-source"), authority.Fail("COMPUTER_APPROVAL_INVALID", "private-source")} {
		if code, source := Disclosed(err); code != "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" || source != "operation-store" {
			t.Fatal("unclassified diagnostics exposed", code, source)
		}
	}
	if code, source := Disclosed(authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")); code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || source != "authority-store" {
		t.Fatal("classified refusal lost", code, source)
	}
	for _, want := range []string{"COMPUTER_APPROVAL_INVALID", "COMPUTER_PATH_INVALID", "COMPUTER_APPROVAL_STORE_UNAVAILABLE", "AUTHORITY_EXPIRED", "AUTHORITY_COMPUTER_MISMATCH"} {
		if code, source := Disclosed(authority.Fail(want, "computer-approval")); code != want || source != "computer-approval" {
			t.Fatal("classified refusal lost", code, source)
		}
	}
}
