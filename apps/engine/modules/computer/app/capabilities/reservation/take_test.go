package reservation

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestOneHolderAtATimeAndASecondIsRefusedAtOnce(t *testing.T) {
	s, _ := open(t)
	hold := func(holder capabilityport.Holder) *capabilityport.TakeResult {
		return s.Take(capabilityport.TakeParams{
			Holder: holder,
		})
	}
	start := hold(capabilityport.HolderStart)
	if start.Release == nil {
		t.Fatal("a free reservation was refused")
	}
	// Nothing waits: this returns while the first still holds.
	if second := hold(capabilityport.HolderChange); second.Release != nil || second.Held.HeldBy != capabilityport.HolderStart {
		t.Fatal("two holders", second.Held.HeldBy)
	}
	if again := hold(capabilityport.HolderStart); again.Release != nil {
		t.Fatal("the same holder took the reservation twice")
	}
	start.Release()
	change := hold(capabilityport.HolderChange)
	if change.Release == nil {
		t.Fatal("a released reservation was refused")
	}
	// A release of the earlier hold releases nothing of the later one.
	start.Release()
	if third := hold(capabilityport.HolderStart); third.Release != nil || third.Held.HeldBy != capabilityport.HolderChange {
		t.Fatal("a stale release freed the reservation", third.Held.HeldBy)
	}
}

func TestAHoldNeedsAKnownHolder(t *testing.T) {
	s, _ := open(t)
	hold := func(holder capabilityport.Holder) *capabilityport.TakeResult {
		return s.Take(capabilityport.TakeParams{
			Holder: holder,
		})
	}
	for _, holder := range []capabilityport.Holder{"", "someone", "agent-admission"} {
		got := hold(holder)
		if got.Release != nil {
			t.Fatal("held for", holder)
		}
	}
	for _, holder := range []capabilityport.Holder{capabilityport.HolderChange, capabilityport.HolderStart} {
		got := hold(holder)
		if got.Release == nil {
			t.Fatal("refused for", holder)
		}
		got.Release()
	}
}
