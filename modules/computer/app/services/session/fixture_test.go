package session

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Renewal reads nothing before a slot's renewal started, then the current
// slot's own cancel and join: the cancel ends that renewal and its join
// closes, and a later read after Close finds none.
func TestFixtureRenewalIsTheCurrentSlotsRenewal(t *testing.T) {
	h := newHarness(t)
	f := FixtureOf(h.service)
	if cancel, done := f.Renewal(); cancel != nil || done != nil {
		t.Fatal("renewal without a slot")
	}
	if _, err := h.openWith(h.openCommand("open")); err != nil {
		t.Fatal(err)
	}
	cancel, done := f.Renewal()
	if cancel == nil || done == nil || done != h.service.current.renewalDone {
		t.Fatal("not the current slot's renewal")
	}
	select {
	case <-done:
		t.Fatal("renewal ended before its cancel")
	default:
	}
	cancel()
	select {
	case <-done:
	case <-time.After(wait):
		t.Fatal("the cancel did not end the renewal")
	}
	if _, err := h.close("close", nil); err != nil {
		t.Fatal(err)
	}
	if cancel, done := f.Renewal(); cancel != nil || done != nil {
		t.Fatal("renewal after close")
	}
}

func TestFixtureHoldPanicsOnSecondRelease(t *testing.T) {
	h := newHarness(t)
	release, err := FixtureOf(h.service).Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release()
	requirePanic(t, "second release", release)
	if enters, leaves := h.admission.Counts(); enters != 1 || leaves != 1 {
		t.Fatal("a refused release left the admission again", enters, leaves)
	}
}

func TestFixtureHoldRefusesAnEndedContext(t *testing.T) {
	h := newHarness(t)
	f := FixtureOf(h.service)
	var nilCtx context.Context
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, ctx := range map[string]context.Context{"nil": nilCtx, "cancelled": cancelled} {
		if release, err := f.Hold(ctx); !errors.Is(err, errUnavailable) || release != nil {
			t.Fatal(name, "context was not refused with the Service's refusal", err)
		}
	}
	release, err := f.Hold(context.Background())
	if err != nil {
		t.Fatal("a refused hold took the admission", err)
	}
	release()
	if enters, leaves := h.admission.Counts(); enters != 1 || leaves != 1 {
		t.Fatal("a refused hold entered the admission", enters, leaves)
	}
}

func TestFixtureHoldExcludesTheAdmission(t *testing.T) {
	h := newHarness(t)
	f := FixtureOf(h.service)
	release, err := f.Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	waiting, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	if _, err := f.Hold(waiting); !errors.Is(err, errUnavailable) {
		t.Fatal("a second hold passed the held admission", err)
	}
	release()
	again, err := f.Hold(context.Background())
	if err != nil {
		t.Fatal("the admission was not freed by the release", err)
	}
	again()
}

func requirePanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal(name, "did not panic")
		}
	}()
	f()
}

func TestFixtureRecoveryStepsAreTheServices(t *testing.T) {
	h := newHarness(t)
	origin := h.recoveryOrigin()
	f := FixtureOf(h.service)
	if err := f.ReserveRecovery(context.Background(), origin); err != nil {
		t.Fatal(err)
	}
	if err := f.CheckRecovery(context.Background(), origin); err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "approval 1", "reserve runtime", "approval 1", "check 1 runtime")
	if got := f.RecoveryDisposition(context.Background(), origin); got != "unavailable" {
		t.Fatal("an unreserved view of a reserved ledger", got)
	}
	h.ports.ledger.ReleaseRecovery()
	if got := f.RecoveryDisposition(context.Background(), origin); got != "settled" {
		t.Fatal(got)
	}
	f.SetClock(&clockDouble{now: h.ports.approval.ExpiresAt})
	if err := f.CheckRecovery(context.Background(), origin); !errors.Is(err, errUnavailable) {
		t.Fatal("the replaced clock was not read", err)
	}
}
