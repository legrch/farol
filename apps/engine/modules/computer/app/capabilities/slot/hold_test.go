package slot

import (
	"sync"
	"testing"
)

func TestAHoldIsRefusedBesideAClaimAndRefusesOne(t *testing.T) {
	slot := New(&sync.Mutex{})
	held := slot.Hold(func() {})
	if held == nil {
		t.Fatal("not held")
	}
	if release := slot.Claim(); release != nil {
		t.Fatal("claimed over a hold")
	}
	held()
	claim := slot.Claim()
	if release := slot.Hold(func() {}); release != nil {
		t.Fatal("held beside a claim")
	}
	claim()
}
