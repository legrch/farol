package ledger

import "testing"

func TestNilCapabilityHasNoProcessView(t *testing.T) {
	var none *testRecords
	if view, err := none.Processes(); view != nil || err != errDependencies {
		t.Fatal("nil records has a process view", err)
	}
}
