package ledger

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// A retirement over a settled ledger is clean; an unsettled record keeps the
// outcome unknown under its own code, and the ledger freezes either way.
func TestRetireKeepsAnUnknownOutcomeUnderItsCode(t *testing.T) {
	_, settled, _ := newRecords(t)
	if err := settled.Retire(context.Background()); err != nil || !FixtureOf(settled).r.ledger.state.Frozen {
		t.Fatal(err)
	}
	_, open, _ := newRecords(t)
	if _, _, err := open.AdmitEdit(context.Background(), "edit", settingsEdit); err != nil {
		t.Fatal(err)
	}
	var failure *authority.Failure
	if err := open.Retire(context.Background()); !errors.As(err, &failure) || *failure != (authority.Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store", Retry: "never"}) {
		t.Fatal(err)
	}
}
