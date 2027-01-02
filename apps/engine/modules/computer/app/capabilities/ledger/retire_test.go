package ledger

import (
	"context"
	"errors"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// A retirement over a settled ledger is clean; an unsettled record keeps the
// outcome unknown under its own code, and the ledger freezes either way.
func TestRetireKeepsAnUnknownOutcomeUnderItsCode(t *testing.T) {
	_, settled, _ := newRecords(t)
	err := settled.Retire(context.Background())
	var frozen bool
	under(settled.ledger, func() { frozen = settled.ledger.state.Frozen })
	if err != nil || !frozen {
		t.Fatal(err)
	}
	_, open, _ := newRecords(t)
	if _, _, err := open.AdmitEdit(context.Background(), repoport.EditParams{
		Operation: "edit",
		Edit:      settingsEdit,
	}); err != nil {
		t.Fatal(err)
	}
	var failure *domain.AuthorityFailure
	if err := open.Retire(context.Background()); !errors.As(err, &failure) || *failure != (domain.AuthorityFailure{
		Code:   "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		Source: "operation-store",
		Retry:  "never",
	}) {
		t.Fatal(err)
	}
}
