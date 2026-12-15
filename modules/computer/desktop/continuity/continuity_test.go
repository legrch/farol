package continuity

import "testing"

func TestForOwnerKeepsATypedNilServiceOutOfTheInterface(t *testing.T) {
	if ForOwner(nil).ready() {
		t.Fatal("a nil service was stored in the owner interface")
	}
}
