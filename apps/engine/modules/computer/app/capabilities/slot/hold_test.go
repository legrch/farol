package slot

import (
	"sync"
	"testing"
)

func TestAHoldIsRefusedBesideAClaimAndRefusesOne(t *testing.T) {
	slot := New(&sync.Mutex{})
	held, ok := slot.Hold(func() {})
	if !ok {
		t.Fatal("not held")
	}
	if _, ok := slot.Claim(); ok {
		t.Fatal("claimed over a hold")
	}
	held()
	claim, _ := slot.Claim()
	if _, ok := slot.Hold(func() {}); ok {
		t.Fatal("held beside a claim")
	}
	claim()
}
