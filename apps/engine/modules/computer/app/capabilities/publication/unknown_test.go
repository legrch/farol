package publication

import "testing"

// Unknown is the root's uncertainty as a holder of the state gate reads it.
func TestUnknownFollowsThePoison(t *testing.T) {
	h := newHarness(t)
	if h.svc.Unknown() {
		t.Fatal("a fresh root is unknown")
	}
	h.svc.Poison()
	if !h.svc.Unknown() {
		t.Fatal("a poisoned root is known")
	}
}
