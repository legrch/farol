package publication

import (
	"context"
	"math"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

func TestFreezeClosesUnderTheEffectsGateAndWithdraws(t *testing.T) {
	h := newHarness(t)
	h.svc.activation.Active = true
	if err := h.svc.Freeze(context.Background()); err != nil || !h.svc.retiring || h.svc.activation.Active || h.svc.activation.Revision != 1 {
		t.Fatal("freeze", err)
	}
	if err := h.svc.Freeze(context.Background()); err != nil || h.svc.activation.Revision != 2 {
		t.Fatal("repeated freeze", err)
	}
	if mutexHeld(&h.effects) {
		t.Fatal("freeze kept the effects gate")
	}
}

// fenceProbe records, each time the fence is taken, whether the effects
// gate is held.
type fenceProbe struct {
	h    *harness
	seen []bool
}

func (p *fenceProbe) Lock() {
	p.seen = append(p.seen, mutexHeld(&p.h.effects))
	p.h.fence.Lock()
}

func (p *fenceProbe) TryLock() bool {
	return p.h.fence.TryLock()
}

func (p *fenceProbe) Unlock() {
	p.h.fence.Unlock()
}

// Freeze withdraws with the effects gate held, so it joins in-flight
// publication and admission work before it closes.
func TestFreezeWithdrawsUnderTheEffectsGate(t *testing.T) {
	h := &harness{}
	probe := &fenceProbe{h: h}
	d := h.dependencies()
	d.Fence = probe
	svc, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Freeze(context.Background()); err != nil || len(probe.seen) != 1 || !probe.seen[0] {
		t.Fatal("freeze outside the effects gate", err, probe.seen)
	}
	if _, err := svc.Withdraw(); err != nil || len(probe.seen) != 2 || probe.seen[1] {
		t.Fatal("withdraw took the effects gate", err, probe.seen)
	}
}

// Closure is permanent even when the freeze refuses.
func TestFreezeRefusalsStillClose(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		ctx  context.Context
		edit func(*Capability)
	}{
		"exhausted": {context.Background(), func(s *Capability) { s.activation.Revision = math.MaxUint64 }},
		"unknown":   {context.Background(), func(s *Capability) { s.unknown = true }},
		"ended":     {ended, func(*Capability) {}},
	} {
		h := newHarness(t)
		c.edit(h.svc)
		if err := h.svc.Freeze(c.ctx); !refusal.Is(err, workspace.Unavailable()) || !h.svc.retiring || h.svc.activation.Active {
			t.Fatal(name, err)
		}
	}
	h := newHarness(t)
	var none context.Context
	if err := h.svc.Freeze(none); !refusal.Is(err, workspace.Unavailable()) || h.svc.retiring {
		t.Fatal("nil context", err)
	}
}
