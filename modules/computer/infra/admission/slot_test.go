package admission

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestOneTaskHoldsTheSlot(t *testing.T) {
	var slot Slot
	if slot.Busy() {
		t.Fatal("a new slot is held")
	}
	release, ok := slot.Claim()
	if !ok || !slot.Busy() {
		t.Fatal("a free slot was not taken")
	}
	if second, ok := slot.Claim(); ok || second != nil {
		t.Fatal("two holders")
	}
	release()
	next, ok := slot.Claim()
	if !ok {
		t.Fatal("the released slot is not free")
	}
	release()
	if !slot.Busy() {
		t.Fatal("a release freed another's claim")
	}
	next()
	if slot.Busy() {
		t.Fatal("still held")
	}
}

func TestOfManyClaimsOneWins(t *testing.T) {
	var slot Slot
	var won atomic.Int32
	var wait sync.WaitGroup
	for range 32 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if _, ok := slot.Claim(); ok {
				won.Add(1)
			}
		}()
	}
	wait.Wait()
	if won.Load() != 1 {
		t.Fatal(won.Load(), "holders")
	}
}

// Checks hold the slot beside each other; a claim and a check refuse each other.
func TestChecksShareTheSlotAndExcludeAClaim(t *testing.T) {
	var slot Slot
	first, ok := slot.Check()
	second, also := slot.Check()
	if !ok || !also || !slot.Busy() || slot.Claimed() {
		t.Fatal("two checks did not hold", ok, also)
	}
	if release, ok := slot.Claim(); ok || release != nil {
		t.Fatal("claimed over a check")
	}
	// A release ends its own check once.
	first()
	first()
	if _, ok := slot.Claim(); ok || !slot.Busy() {
		t.Fatal("one release ended both checks")
	}
	second()
	if slot.Busy() {
		t.Fatal("still held")
	}
	claim, ok := slot.Claim()
	if !ok || !slot.Claimed() {
		t.Fatal("not free after the checks")
	}
	if release, ok := slot.Check(); ok || release != nil {
		t.Fatal("checked over a claim")
	}
	claim()
	if release, ok := slot.Check(); !ok {
		t.Fatal("not free after the claim")
	} else {
		release()
	}
}

func TestAClaimAndChecksNeverHoldTogether(t *testing.T) {
	var slot Slot
	var claimed, checking atomic.Int32
	var wait sync.WaitGroup
	for worker := range 8 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for range 500 {
				if worker%4 == 0 {
					if release, ok := slot.Claim(); ok {
						claimed.Add(1)
						if checking.Load() != 0 {
							t.Error("claimed beside a check")
						}
						claimed.Add(-1)
						release()
					}
				} else if release, ok := slot.Check(); ok {
					checking.Add(1)
					if claimed.Load() != 0 {
						t.Error("checked beside a claim")
					}
					checking.Add(-1)
					release()
				}
			}
		}()
	}
	wait.Wait()
	if slot.Busy() {
		t.Fatal("still held")
	}
}

// EndChecks frees the slot of every check that lasts between its calls and
// tells each once, outside the lock; a call under way ends by itself.
func TestTheHoldsOfChecksAreEnded(t *testing.T) {
	var slot Slot
	told := 0
	hold := func() func() {
		t.Helper()
		release, ok := slot.Hold(func() { told++; slot.Busy() })
		if !ok {
			t.Fatal("not held")
		}
		return release
	}
	first, second := hold(), hold()
	call, _ := slot.Check()
	second()
	slot.EndChecks()
	if _, ok := slot.Claim(); ok || told != 1 {
		t.Fatal("a call under way was overtaken, or a check that ended was told", told)
	}
	call()
	claim, ok := slot.Claim()
	if !ok {
		t.Fatal("an ended hold kept the slot")
	}
	// What was ended frees nothing any more, and nothing is held over a claim.
	first()
	if _, ok := slot.Hold(func() {}); ok || !slot.Claimed() {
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

// While a Stop is under way no check begins that lasts or that may send. A
// check that already sent still records what it came to.
func TestAStopLetsNoCheckBegin(t *testing.T) {
	var slot Slot
	first, second := slot.Stop(), slot.Stop()
	if slot.Busy() {
		t.Fatal("a Stop holds the slot")
	}
	refused := func() bool {
		_, held := slot.Hold(func() {})
		_, sends := slot.Send()
		return !held && !sends
	}
	if !refused() {
		t.Fatal("a check began")
	}
	release, ok := slot.Check()
	if !ok {
		t.Fatal("a record was refused")
	}
	release()
	first()
	first()
	if !refused() {
		t.Fatal("one Stop ended the other")
	}
	second()
	send, ok := slot.Send()
	if !ok || !slot.Busy() {
		t.Fatal("not free after the Stops")
	}
	send()
	if slot.Busy() {
		t.Fatal("still held")
	}
}
