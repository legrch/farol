package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// A handle is the slot's identity: two slots of equal state are two handles,
// and a handle of a slot equals only itself.
func TestSlotHandleIsTheSlotsIdentity(t *testing.T) {
	h := newHarness(t)
	slot := h.open("first")
	var handle SlotHandle = slot
	if handle != SlotHandle(slot) || handle == SlotHandle(h.copyCurrent()) {
		t.Fatal("handle is not the slot's identity")
	}
	if handle.Binding() != slot.Binding() || handle.Execution() != slot.Execution() {
		t.Fatal("handle reads another slot")
	}
}

func TestIdentityOfReadsTheBuildAndTheRootWhenCalled(t *testing.T) {
	build, owner := "early", "early"
	identity := IdentityOf(func() string { return build }, func() authority.PublicationIdentity {
		return authority.PublicationIdentity{ProfileID: "profile", BackendGeneration: "backend", OwnerID: owner, ComputerID: "computer"}
	})
	build, owner = "build", "owner"
	want := client.ConnectorIdentity{BuildID: "build", ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", ComputerID: "computer"}
	if got := identity(); got != want {
		t.Fatal(got)
	}
}
