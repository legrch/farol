package publication

import (
	"context"
	"sync"
	"testing"
)

func TestFixtureReadsAndSetsWithoutTheGates(t *testing.T) {
	h := newHarness(t)
	f := FixtureOf(h.svc)
	var own sync.Mutex
	if f.GuardGate(NewGuard(h.svc, &own, context.Background(), guardHost, guardPublication, 1)) != Gate(&own) {
		t.Fatal("fixture guard gate")
	}
	h.effects.Lock()
	h.state.Lock()
	f.SetRevision(3)
	h.state.Unlock()
	h.effects.Unlock()
	if h.svc.activation.Revision != 3 {
		t.Fatal("fixture revision", h.svc.activation.Revision)
	}
}
