package reservation

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestOneHolderAtATimeAndASecondIsRefusedAtOnce(t *testing.T) {
	s, _ := open(t)
	hold := func(holder capabilityport.Holder) (func(), capabilityport.Held) { return s.Take(holder, "") }
	start, _ := hold(capabilityport.HolderStart)
	if start == nil {
		t.Fatal("a free reservation was refused")
	}
	// Nothing waits: this returns while the first still holds.
	if release, second := hold(capabilityport.HolderChange); release != nil || second.HeldBy != capabilityport.HolderStart {
		t.Fatal("two holders", second.HeldBy)
	}
	start()
	change, _ := hold(capabilityport.HolderChange)
	if change == nil {
		t.Fatal("a released reservation was refused")
	}
	// A release of the earlier hold releases nothing of the later one.
	start()
	if release, third := hold(capabilityport.HolderStart); release != nil || third.HeldBy != capabilityport.HolderChange {
		t.Fatal("a stale release freed the reservation", third.HeldBy)
	}
}

func TestAHoldNeedsAKnownHolder(t *testing.T) {
	s, _ := open(t)
	hold := func(holder capabilityport.Holder) (func(), capabilityport.Held) { return s.Take(holder, "") }
	for _, holder := range []capabilityport.Holder{"", "someone", "agent-admission"} {
		got, _ := hold(holder)
		if got != nil {
			t.Fatal("held for", holder)
		}
	}
	for _, holder := range []capabilityport.Holder{capabilityport.HolderChange, capabilityport.HolderStart} {
		got, _ := hold(holder)
		if got == nil {
			t.Fatal("refused for", holder)
		}
		got()
	}
}
