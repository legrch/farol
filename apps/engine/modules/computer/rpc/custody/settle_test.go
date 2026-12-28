package custody

import (
	"testing"
)

func TestASettlementOfNoKeySaysThatNoneIsStored(t *testing.T) {
	r := route(t)
	_, answer := r.call("computer.custody.settle", "operation-1", struct{}{})
	if answer.Status != "done" || answer.Stored == nil || *answer.Stored || len(r.keys.saved) != 0 {
		t.Fatal(answer.Status, said(answer.Code), answer.Stored)
	}
}
