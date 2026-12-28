package delivery

import (
	"reflect"
	"testing"
)

func TestDeliveryPreparedOutcomeIsPendingWithoutReceipt(t *testing.T) {
	f := deliveryUnder(t)
	pending := retained(f.identity)
	f.store.snapshot.Pending = &pending
	f.outcomes.out = &Outcome{OperationID: pending.OperationID, WorkspaceID: pending.WorkspaceID, ComputerGeneration: pending.ComputerGeneration, Phase: "prepared", Publication: "durable"}
	out, err := f.observe(pending)
	if err != nil || !reflect.DeepEqual(out.Offer, Offer{Pending: pending}) || f.minted != 0 || len(f.receipts) != 0 || f.store.saves != 0 {
		t.Fatalf("prepared %+v %v", out, err)
	}
}
