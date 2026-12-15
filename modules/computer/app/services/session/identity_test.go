package session

import "testing"

// A handle is the slot's identity: two slots of equal state are two handles,
// and a handle of a slot equals only itself.
func TestSlotHandleIsTheSlotsIdentity(t *testing.T) {
	h := newHarness(t)
	slot := h.open("first")
	var handle SlotHandle = slot
	if handle != SlotHandle(slot) || handle == SlotHandle(FixtureOf(h.service).CopyCurrent()) {
		t.Fatal("handle is not the slot's identity")
	}
	if handle.Binding() != slot.Binding() || handle.Execution() != slot.Execution() {
		t.Fatal("handle reads another slot")
	}
}
