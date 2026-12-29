package publication

import (
	"context"
	"errors"
	"math"
	"testing"
)

func TestFreezeClosesUnderTheEffectsGateAndWithdraws(t *testing.T) {
	h := newHarness(t)
	h.svc.activation.Active = true
	if _, err := h.svc.Freeze(context.Background(), FreezeCommand{}); err != nil || !h.svc.retiring || h.svc.activation.Active || h.svc.activation.Revision != 1 {
		t.Fatal("freeze", err)
	}
	if _, err := h.svc.Freeze(context.Background(), FreezeCommand{}); err != nil || h.svc.activation.Revision != 2 {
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

func (p *fenceProbe) TryLock() bool { return p.h.fence.TryLock() }

func (p *fenceProbe) Unlock() { p.h.fence.Unlock() }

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
	if _, err := svc.Freeze(context.Background(), FreezeCommand{}); err != nil || len(probe.seen) != 1 || !probe.seen[0] {
		t.Fatal("freeze outside the effects gate", err, probe.seen)
	}
	if _, err := svc.Withdraw(context.Background(), WithdrawCommand{}); err != nil || len(probe.seen) != 2 || probe.seen[1] {
		t.Fatal("withdraw took the effects gate", err, probe.seen)
	}
}

// Closure is permanent even when the freeze refuses.
func TestFreezeRefusalsStillClose(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		ctx  context.Context
		edit func(*Service)
	}{
		"exhausted": {context.Background(), func(s *Service) { s.activation.Revision = math.MaxUint64 }},
		"unknown":   {context.Background(), func(s *Service) { s.unknown = true }},
		"ended":     {ended, func(*Service) {}},
	} {
		h := newHarness(t)
		c.edit(h.svc)
		if out, err := h.svc.Freeze(c.ctx, FreezeCommand{}); !errors.Is(err, errUnavailable) || out != nil || !h.svc.retiring || h.svc.activation.Active {
			t.Fatal(name, out, err)
		}
	}
	h := newHarness(t)
	var none context.Context
	if _, err := h.svc.Freeze(none, FreezeCommand{}); !errors.Is(err, errUnavailable) || h.svc.retiring {
		t.Fatal("nil context", err)
	}
}
