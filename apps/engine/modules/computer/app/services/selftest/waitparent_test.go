package selftest

import "testing"

func TestWaitParentReturnsWhenNoParentWasAdmitted(t *testing.T) {
	h := newHarness(t, t.Context())
	result, err := h.v.WaitParent(t.Context(), WaitParentCommand{})
	if err != nil || result == nil || h.v.s.Parent() != "settled" {
		t.Fatal(result, err, h.v.s.Parent())
	}
}
