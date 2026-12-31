package slot

import (
	"sync"
	"testing"
)

func TestBusyWhileACheckHolds(t *testing.T) {
	slot := New(&sync.Mutex{})
	release, _ := slot.Check()
	if !slot.Busy() {
		t.Fatal("a check does not show")
	}
	release()
	if slot.Busy() {
		t.Fatal("still held")
	}
}
