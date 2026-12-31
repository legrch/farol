package slot

import (
	"sync"
	"testing"
)

func TestClaimedSaysAClaimAlone(t *testing.T) {
	slot := New(&sync.Mutex{})
	release, _ := slot.Check()
	if slot.Claimed() {
		t.Fatal("a check reads as a claim")
	}
	release()
	claim, _ := slot.Claim()
	if !slot.Claimed() {
		t.Fatal("a claim does not show")
	}
	claim()
}
