package ledger

import "testing"

func TestNilCapabilityHasNoStageView(t *testing.T) {
	var none *testRecords
	if view, err := none.Stages(); view != nil || err != errDependencies {
		t.Fatal("nil records has a stage view", err)
	}
}
