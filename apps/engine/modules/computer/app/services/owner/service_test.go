package owner

import (
	"errors"
	"testing"
)

func TestTheOwnerReportsTheCommandLedgerFailure(t *testing.T) {
	failure := errors.New("ledger")
	result, err := New(Deps{Commands: inventory{err: failure}}).List(t.Context(), ListQuery{})
	if result != nil || err != failure {
		t.Fatal(result, err)
	}
}
