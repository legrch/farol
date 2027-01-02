package slot

import (
	"sync"
	"testing"
)

// EndChecks frees the slot of every check that lasts between its calls and
// tells each once, outside the lock; a call under way ends by itself.
func TestTheHoldsOfChecksAreEnded(t *testing.T) {
	slot := New(&sync.Mutex{})
	told := 0
	hold := func() func() {
		t.Helper()
		release := slot.Hold(func() { told++; slot.Busy() })
		if release == nil {
			t.Fatal("not held")
		}
		return release
	}
	first, second := hold(), hold()
	call := slot.Check()
	second()
	slot.EndChecks()
	if release := slot.Claim(); release != nil || told != 1 {
		t.Fatal("a call under way was overtaken, or a check that ended was told", told)
	}
	call()
	claim := slot.Claim()
	if claim == nil {
		t.Fatal("an ended hold kept the slot")
	}
	// What was ended frees nothing any more, and nothing is held over a claim.
	first()
	if release := slot.Hold(func() {}); release != nil || !slot.Claimed() {
		t.Fatal("held beside a claim")
	}
	slot.EndChecks()
	if !slot.Claimed() || told != 1 {
		t.Fatal("a claim was ended", told)
	}
	claim()
	third := hold()
	third()
	if slot.Busy() {
		t.Fatal("still held")
	}
}
