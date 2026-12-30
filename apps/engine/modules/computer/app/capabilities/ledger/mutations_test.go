package ledger

import "testing"

func TestNilCapabilityHasNoMutationView(t *testing.T) {
	var none *testRecords
	if view, err := none.Mutations(); view != nil || err != errDependencies {
		t.Fatal("nil records has a mutation view", err)
	}
}
