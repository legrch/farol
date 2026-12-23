package publication

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"
)

func TestDeactivateClaimsWithdrawsThenReadsTheStore(t *testing.T) {
	h := newHarness(t)
	h.svc.active = true
	out, err := h.svc.Deactivate(context.Background(), DeactivateCommand{OperationID: "op"})
	if err != nil || *out != (DeactivateResult{Fence: 1, StoreRevision: 7}) || h.svc.active || len(h.claimed) != 1 || h.statuses != 1 {
		t.Fatal(out, err)
	}
}

// Refusals keep their order: an ended context claims nothing, a refused
// claim withdraws nothing, an exhausted fence reads no Store, and a Store
// failure after the withdrawal leaves the fence withdrawn.
func TestDeactivateRefusalOrder(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var none context.Context
	for name, c := range map[string]context.Context{"nil": none, "ended": ctx} {
		h := newHarness(t)
		if out, err := h.svc.Deactivate(c, DeactivateCommand{OperationID: "op"}); !errors.Is(err, errUnavailable) || out != nil || len(h.claimed) != 0 || len(h.stateHeld) != 0 {
			t.Fatal(name, out, err)
		}
	}
	h := newHarness(t)
	refused := errors.New("claimed")
	h.refuse = refused
	if _, err := h.svc.Deactivate(context.Background(), DeactivateCommand{OperationID: "op"}); !errors.Is(err, refused) || h.svc.revision != 0 || h.statuses != 0 {
		t.Fatal("claim refusal", err)
	}
	h.svc.revision = math.MaxUint64
	if _, err := h.svc.Deactivate(context.Background(), DeactivateCommand{OperationID: "op"}); !errors.Is(err, errUnavailable) || !h.svc.exhausted || h.statuses != 0 {
		t.Fatal("exhausted", err)
	}
	h = newHarness(t)
	h.statusErr = errStatus
	h.svc.active = true
	if out, err := h.svc.Deactivate(context.Background(), DeactivateCommand{OperationID: "op"}); !errors.Is(err, errStatus) || out != nil || h.svc.active || h.svc.revision != 1 {
		t.Fatal("status failure", out, err)
	}
}

// Deactivate never waits for the effects gate.
func TestDeactivateDoesNotTakeTheEffectsGate(t *testing.T) {
	h := newHarness(t)
	h.effects.Lock()
	defer h.effects.Unlock()
	if _, err := h.svc.Deactivate(context.Background(), DeactivateCommand{OperationID: "op"}); err != nil {
		t.Fatal(err)
	}
	if out, err := h.svc.Withdraw(context.Background(), WithdrawCommand{}); err != nil || out.Fence != 2 {
		t.Fatal(out, err)
	}
}

func TestWithdrawAdvancesWithoutAClaim(t *testing.T) {
	h := newHarness(t)
	h.svc.active = true
	if out, err := h.svc.Withdraw(context.Background(), WithdrawCommand{}); err != nil || out.Fence != 1 || h.svc.active || len(h.stateHeld) != 0 {
		t.Fatal(out, err)
	}
	h.svc.exhausted = true
	if out, err := h.svc.Withdraw(context.Background(), WithdrawCommand{}); !errors.Is(err, errUnavailable) || out != nil {
		t.Fatal(out, err)
	}
}

// Poison withdraws the fence before it marks the root unknown, and an
// exhausted fence still ends unknown.
func TestPoisonWithdrawsBeforeUnknown(t *testing.T) {
	h := newHarness(t)
	h.svc.active = true
	if _, err := h.svc.Poison(context.Background(), PoisonCommand{}); err != nil || h.svc.active || h.svc.revision != 1 || !h.svc.unknown {
		t.Fatal("poison", err)
	}
	h = newHarness(t)
	h.svc.revision, h.svc.active = math.MaxUint64, true
	if _, err := h.svc.Poison(context.Background(), PoisonCommand{}); err != nil || h.svc.active || !h.svc.exhausted || !h.svc.unknown {
		t.Fatal("exhausted poison", err)
	}
	if mutexHeld(&h.fence) || mutexHeld(&h.state) {
		t.Fatal("poison kept a gate")
	}
}

// The settings document's withdrawal lets the admission under way finish: it
// waits for the effects gate and withdraws holding it, so that no other starts
// in between.
func TestDeactivateAfterAdmissionWaitsForTheEffectsGate(t *testing.T) {
	h := newHarness(t)
	h.timers.armed = make(chan time.Duration, 8)
	h.effects.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := h.svc.DeactivateAfterAdmission(context.Background(), DeactivateAfterAdmissionCommand{OperationID: "op"})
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
	if err := <-done; err != nil || !held || h.svc.revision != 1 || mutexHeld(&h.effects) {
		t.Fatal(err, held, h.svc.revision)
	}
}

// An admission that does not end is not waited for past the bound.
func TestDeactivateAfterAdmissionWithdrawsAfterTheBound(t *testing.T) {
	h := newHarness(t)
	h.timers.armed = make(chan time.Duration, 8)
	h.effects.Lock()
	defer h.effects.Unlock()
	done := make(chan *DeactivateAfterAdmissionResult, 1)
	go func() {
		out, err := h.svc.DeactivateAfterAdmission(context.Background(), DeactivateAfterAdmissionCommand{OperationID: "op"})
		if err != nil {
			t.Error(err)
		}
		done <- out
	}()
	<-h.timers.armed
	<-h.timers.armed
	h.timers.expireFirst()
	if out := <-done; out == nil || out.Fence != 1 {
		t.Fatal(out)
	}
}

// An admission starts from a withdrawn fence: an active one is withdrawn at
// once, whoever holds the gate. An ended caller withdraws nothing.
func TestDeactivateAfterAdmissionDoesNotWaitWithoutOne(t *testing.T) {
	h := newHarness(t)
	h.effects.Lock()
	defer h.effects.Unlock()
	h.svc.active = true
	out, err := h.svc.DeactivateAfterAdmission(context.Background(), DeactivateAfterAdmissionCommand{OperationID: "op"})
	if made, _ := h.timers.counts(); err != nil || out.Fence != 1 || h.svc.active || made != 0 {
		t.Fatal(out, err, made)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if out, err = h.svc.DeactivateAfterAdmission(ended, DeactivateAfterAdmissionCommand{OperationID: "other"}); out != nil || !errors.Is(err, errUnavailable) || len(h.claimed) != 1 {
		t.Fatal(out, err)
	}
}

// From before its wait a withdrawal stands: nothing is current and nothing is
// activated, while the fence stays where the admission under way started. Only
// a publication at a later fence ends it.
func TestAWithdrawalUnderWayActivatesNothing(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.timers.armed = make(chan time.Duration, 8)
	h.svc.revision = 3
	h.effects.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := h.svc.DeactivateAfterAdmission(ctx, DeactivateAfterAdmissionCommand{OperationID: "op"})
		done <- err
	}()
	<-h.timers.armed
	<-h.timers.armed
	withdrawing := func() bool {
		out, err := h.svc.Withdrawing(ctx, WithdrawingQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return out.Withdrawing
	}
	active := func() bool {
		out, err := h.svc.Active(ctx, ActiveQuery{Fence: 3})
		if err != nil {
			t.Fatal(err)
		}
		return out.Active
	}
	if !withdrawing() {
		t.Fatal("no withdrawal stands during the wait")
	}
	if _, err := h.svc.Commit(ctx, CommitCommand{Fence: 3, Activate: true}); err != nil || h.svc.active || h.svc.unknown {
		t.Fatal("the settling admission", err, h.svc.active)
	}
	if _, err := h.svc.Activate(ctx, ActivateCommand{Fence: 3}); err != nil || h.svc.active {
		t.Fatal("activation", err, h.svc.active)
	}
	// Even an active bit serves no reader.
	h.svc.active = true
	if active() {
		t.Fatal("current beside a withdrawal")
	}
	h.svc.active = false
	h.effects.Unlock()
	h.timers.expire()
	if err := <-done; err != nil || h.svc.revision != 4 {
		t.Fatal(err, h.svc.revision)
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
