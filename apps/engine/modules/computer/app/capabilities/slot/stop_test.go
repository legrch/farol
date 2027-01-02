package slot

import (
	"sync"
	"testing"
)

// While a Stop is under way no check begins that lasts. A record is still
// taken.
func TestAStopLetsNoCheckBegin(t *testing.T) {
	slot := New(&sync.Mutex{})
	first, second := slot.Stop(), slot.Stop()
	if slot.Busy() {
		t.Fatal("a Stop holds the slot")
	}
	refused := func() bool {
		held := slot.Hold(func() {})
		return held == nil
	}
	if !refused() {
		t.Fatal("a check began")
	}
	release := slot.Check()
	if release == nil {
		t.Fatal("a record was refused")
	}
	release()
	first()
	first()
	if !refused() {
		t.Fatal("one Stop ended the other")
	}
	second()
	held := slot.Hold(func() {})
	if held == nil || !slot.Busy() {
		t.Fatal("not free after the Stops")
	}
	held()
	if slot.Busy() {
		t.Fatal("still held")
	}
}
