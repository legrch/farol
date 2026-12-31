package delivery

import (
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestDeliveryPreparedOutcomeIsPendingWithoutReceipt(t *testing.T) {
	f := deliveryUnder(t)
	pending := retained(f.identity)
	f.store.snapshot.Pending = &pending
	f.outcomes.out = &state.Outcome{OperationID: pending.OperationID, WorkspaceID: pending.WorkspaceID, ComputerGeneration: pending.ComputerGeneration, Phase: "prepared", Publication: "durable"}
	out, err := f.observe(pendingOf(pending))
	if err != nil || !reflect.DeepEqual(out, &capability.FolderOffer{Receipt: capability.FolderReceipt{Pending: pendingOf(pending)},
		OperationID: pending.OperationID, WorkspaceID: pending.WorkspaceID}) || f.minted != 0 || len(f.receipts) != 0 || f.store.saves != 0 {
		t.Fatalf("prepared %+v %v", out, err)
	}
}
