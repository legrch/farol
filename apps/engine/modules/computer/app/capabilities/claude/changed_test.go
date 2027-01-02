package claude

import "testing"

func TestChangedKeepsTheSubscriptionUntilASignal(t *testing.T) {
	c := compose(&approvalGate{})
	before := c.Changed()
	if before != c.Changed() || closed(before) {
		t.Fatal("the subscription moved without a signal")
	}
	c.signal()
	if !closed(before) || before == c.Changed() {
		t.Fatal("the signal did not end the subscription")
	}
}
