package publication

import (
	"context"
	"errors"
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
	f.SetActive(true)
	f.SetExhausted(true)
	f.SetUnknown(true)
	h.svc.retiring = true
	if f.Revision() != 3 || !f.Active() || !f.Exhausted() || !f.Unknown() || !f.Retiring() || !f.Revoked() {
		t.Fatal("fixture reads")
	}
	h.state.Unlock()
	h.effects.Unlock()
	f.SetActive(false)
	f.SetExhausted(false)
	f.SetUnknown(false)
	if fence, err := f.Withdraw(); err != nil || fence != 4 || !f.Inactive(4) {
		t.Fatal("fixture withdraw", fence, err)
	}
	if err := f.Activate(4); err != nil || !f.Active() || f.Inactive(4) {
		t.Fatal("fixture activate", err)
	}
	if err := f.Activate(4); !errors.Is(err, errUnavailable) {
		t.Fatal("fixture second activate", err)
	}
}
