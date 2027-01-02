package owner

import (
	"context"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

func TestRetireFreezesTheLedgerAndAsksNothingOfNoOwner(t *testing.T) {
	var absent *Capability
	if err := absent.Retire(); err != nil {
		t.Fatal(err)
	}
	o := composed(t)
	if err := o.Retire(); err != nil {
		t.Fatal(err)
	}
	if admitted, err := o.AdmitEdit(context.Background(), repoport.EditParams{
		Operation: "edit",
		Edit:      ledger.Edit{},
	}); admitted.Refusal != ledger.Frozen || err != nil {
		t.Fatal("retirement left the ledger open", admitted.Refusal, err)
	}
}
