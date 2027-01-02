package slot

import (
	"sync"
	"sync/atomic"
	"testing"
)

// Checks hold the slot beside each other; a claim and a check refuse each other.
func TestChecksShareTheSlotAndExcludeAClaim(t *testing.T) {
	slot := New(&sync.Mutex{})
	first := slot.Check()
	second := slot.Check()
	if first == nil || second == nil || !slot.Busy() || slot.Claimed() {
		t.Fatal("two checks did not hold")
	}
	if release := slot.Claim(); release != nil {
		t.Fatal("claimed over a check")
	}
	// A release ends its own check once.
	first()
	first()
	if release := slot.Claim(); release != nil || !slot.Busy() {
		t.Fatal("one release ended both checks")
	}
	second()
	if slot.Busy() {
		t.Fatal("still held")
	}
	claim := slot.Claim()
	if claim == nil || !slot.Claimed() {
		t.Fatal("not free after the checks")
	}
	if release := slot.Check(); release != nil {
		t.Fatal("checked over a claim")
	}
	claim()
	if release := slot.Check(); release == nil {
		t.Fatal("not free after the claim")
	} else {
		release()
	}
}

func TestAClaimAndChecksNeverHoldTogether(t *testing.T) {
	slot := New(&sync.Mutex{})
	var claimed, checking atomic.Int32
	var wait sync.WaitGroup
	for worker := range 8 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for range 500 {
				if worker%4 == 0 {
					if release := slot.Claim(); release != nil {
						claimed.Add(1)
						if checking.Load() != 0 {
							t.Error("claimed beside a check")
						}
						claimed.Add(-1)
						release()
					}
				} else if release := slot.Check(); release != nil {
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
