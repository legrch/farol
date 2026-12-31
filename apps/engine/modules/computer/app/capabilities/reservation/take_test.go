package reservation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

func TestOneHolderAtATimeAndASecondIsRefusedAtOnce(t *testing.T) {
	s, _ := open(t)
	hold := func(holder capability.Holder) (func(), capability.Held) { return s.Take(holder, "") }
	start, _ := hold(capability.HolderStart)
	if start == nil {
		t.Fatal("a free reservation was refused")
	}
	// Nothing waits: this returns while the first still holds.
	if release, second := hold(capability.HolderChange); release != nil || second.HeldBy != capability.HolderStart {
		t.Fatal("two holders", second.HeldBy)
	}
	start()
	change, _ := hold(capability.HolderChange)
	if change == nil {
		t.Fatal("a released reservation was refused")
	}
	// A release of the earlier hold releases nothing of the later one.
	start()
	if release, third := hold(capability.HolderStart); release != nil || third.HeldBy != capability.HolderChange {
		t.Fatal("a stale release freed the reservation", third.HeldBy)
	}
}

func TestAHoldNeedsAKnownHolder(t *testing.T) {
	s, _ := open(t)
	hold := func(holder capability.Holder) (func(), capability.Held) { return s.Take(holder, "") }
	for _, holder := range []capability.Holder{"", "someone", "agent-admission"} {
		got, _ := hold(holder)
		if got != nil {
			t.Fatal("held for", holder)
		}
	}
	for _, holder := range []capability.Holder{capability.HolderChange, capability.HolderStart} {
		got, _ := hold(holder)
		if got == nil {
			t.Fatal("refused for", holder)
		}
		got()
	}
}
