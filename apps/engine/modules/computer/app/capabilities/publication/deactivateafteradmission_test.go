package publication

import (
	"context"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

// The settings document's withdrawal lets the admission under way finish: it
// waits for the effects gate and withdraws holding it, so that no other starts
// in between.
func TestDeactivateAfterAdmissionWaitsForTheEffectsGate(t *testing.T) {
	h := newHarness(t)
	h.timers.armed = make(chan time.Duration, 8)
	h.effects.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := h.svc.DeactivateAfterAdmission(context.Background(), "op")
		done <- err
	}()
	// The bound, then the first pause between tries of the gate.
	if bound, retry := <-h.timers.armed, <-h.timers.armed; bound != 2*time.Second || retry != gateRetry {
		t.Fatal(bound, retry)
	}
	select {
	case err := <-done:
		t.Fatal("withdrawn across the admission", err)
	default:
	}
	held := false
	h.afterClaim = func() { held = mutexHeld(&h.effects) }
	h.effects.Unlock()
	h.timers.expire()
	if err := <-done; err != nil || !held || h.svc.activation.Revision != 1 || mutexHeld(&h.effects) {
		t.Fatal(err, held, h.svc.activation.Revision)
	}
}

// An admission that does not end is not waited for past the bound.
func TestDeactivateAfterAdmissionWithdrawsAfterTheBound(t *testing.T) {
	h := newHarness(t)
	h.timers.armed = make(chan time.Duration, 8)
	h.effects.Lock()
	defer h.effects.Unlock()
	done := make(chan uint64, 1)
	go func() {
		result, err := h.svc.DeactivateAfterAdmission(context.Background(), "op")
		if err != nil {
			t.Error(err)
		}
		done <- result
	}()
	<-h.timers.armed
	<-h.timers.armed
	h.timers.expireFirst()
	if fence := <-done; fence != 1 {
		t.Fatal(fence)
	}
}

// An admission starts from a withdrawn fence: an active one is withdrawn at
// once, whoever holds the gate. An ended caller withdraws nothing.
func TestDeactivateAfterAdmissionDoesNotWaitWithoutOne(t *testing.T) {
	h := newHarness(t)
	h.effects.Lock()
	defer h.effects.Unlock()
	h.svc.activation.Active = true
	result, err := h.svc.DeactivateAfterAdmission(context.Background(), "op")
	if made, _ := h.timers.counts(); err != nil || result != 1 || h.svc.activation.Active || made != 0 {
		t.Fatal(result, err, made)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if result, err = h.svc.DeactivateAfterAdmission(ended, "other"); result != 0 || !refusal.Is(err, workspace.Unavailable()) || len(h.claimed) != 1 {
		t.Fatal(result, err)
	}
}

// From before its wait a withdrawal stands: nothing is current and nothing is
// activated, while the fence stays where the admission under way started. Only
// a publication at a later fence ends it.
func TestAWithdrawalUnderWayActivatesNothing(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.timers.armed = make(chan time.Duration, 8)
	h.svc.activation.Revision = 3
	h.effects.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := h.svc.DeactivateAfterAdmission(ctx, "op")
		done <- err
	}()
	<-h.timers.armed
	<-h.timers.armed
	withdrawing := h.svc.Withdrawing
	active := func() bool { return h.svc.Active(3) }
	if !withdrawing() {
		t.Fatal("no withdrawal stands during the wait")
	}
	if err := h.svc.Commit(capabilityport.CommitParams{
		Fence:    3,
		Activate: true,
		Install:  nil,
	}); err != nil || h.svc.activation.Active || h.svc.unknown {
		t.Fatal("the settling admission", err, h.svc.activation.Active)
	}
	// Even an active bit serves no reader.
	h.svc.activation.Active = true
	if active() {
		t.Fatal("current beside a withdrawal")
	}
	h.svc.activation.Active = false
	h.effects.Unlock()
	h.timers.expire()
	if err := <-done; err != nil || h.svc.activation.Revision != 4 {
		t.Fatal(err, h.svc.activation.Revision)
	}
	// A publication that was under way when the withdrawal began ends nothing.
	h.svc.published(3)
	if !withdrawing() {
		t.Fatal("ended by an older publication")
	}
	h.svc.published(4)
	if withdrawing() {
		t.Fatal("not ended by a fresh publication")
	}
}
