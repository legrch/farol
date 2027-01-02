package slot

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestOneTaskHoldsTheSlot(t *testing.T) {
	slot := New(&sync.Mutex{})
	if slot.Busy() {
		t.Fatal("a new slot is held")
	}
	release := slot.Claim()
	if release == nil || !slot.Busy() {
		t.Fatal("a free slot was not taken")
	}
	if second := slot.Claim(); second != nil {
		t.Fatal("two holders")
	}
	release()
	next := slot.Claim()
	if next == nil {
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
	slot := New(&sync.Mutex{})
	var won atomic.Int32
	var wait sync.WaitGroup
	for range 32 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if release := slot.Claim(); release != nil {
				won.Add(1)
			}
		}()
	}
	wait.Wait()
	if won.Load() != 1 {
		t.Fatal(won.Load(), "holders")
	}
}
