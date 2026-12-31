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
	slot := New(&sync.Mutex{})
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
