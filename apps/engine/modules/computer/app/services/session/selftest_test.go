package session

import (
	"context"
	"errors"
	"testing"
)

func TestSelfTestSlotHandsOutOnlyTheUsableCurrentSlot(t *testing.T) {
	h := newHarness(t)
	if _, err := h.service.SelfTestSlot(context.Background(), SelfTestSlotQuery{}); !errors.Is(err, errUnavailable) {
		t.Fatal("no slot handed out", err)
	}
	slot := h.open("first")
	out, err := h.service.SelfTestSlot(context.Background(), SelfTestSlotQuery{})
	if err != nil || out == nil || out.Slot != SlotHandle(slot) {
		t.Fatal("current slot not handed out", out, err)
	}
	h.service.current.closing = true
	if _, err := h.service.SelfTestSlot(context.Background(), SelfTestSlotQuery{}); !errors.Is(err, errUnavailable) {
		t.Fatal("closing slot handed out", err)
	}
	h.service.current.closing = false
	h.service.current.startupUncertain = true
	if _, err := h.service.SelfTestSlot(context.Background(), SelfTestSlotQuery{}); !errors.Is(err, errUnavailable) {
		t.Fatal("startup-uncertain slot handed out", err)
	}
}

// A self-test request names no slot: after Close and Open it runs against the
// new one, and the closed slot is never handed out again.
func TestSelfTestSlotFollowsTheCurrentSlotAcrossReopen(t *testing.T) {
	h := newHarness(t)
	old := h.open("first")
	if _, err := h.close("close", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := h.service.SelfTestSlot(context.Background(), SelfTestSlotQuery{}); !errors.Is(err, errUnavailable) {
		t.Fatal("closed slot handed out", err)
	}
	current := h.open("second")
	out, err := h.service.SelfTestSlot(context.Background(), SelfTestSlotQuery{})
	if err != nil || out.Slot != SlotHandle(current) || out.Slot == SlotHandle(old) {
		t.Fatal("not the new slot", out, err)
	}
}

// The slot is read under the admission, which is released before the handle
// is returned and on every refusal.
func TestSelfTestSlotReadsUnderTheAdmissionAndReleasesIt(t *testing.T) {
	h := newHarness(t)
	hook := &leaveHook{Admission: h.admission}
	d := h.dependencies(h.lifetime, func() {})
	d.Admission = hook
	service, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	slot := service.install(SlotSpec[parts]{Guard: guardDouble{h.calls}, Owner: h.owner, Attachment: parts{"first"}})
	slot.startupUncertain = false
	hook.after = func() { slot.closing = true } // closed the moment the admission is released
	out, err := service.SelfTestSlot(context.Background(), SelfTestSlotQuery{})
	if err != nil || out.Slot != SlotHandle(slot) {
		t.Fatal("read the slot after the admission was released", out, err)
	}
	if enters, leaves := h.admission.Counts(); enters != 1 || leaves != 1 {
		t.Fatal("admission not taken and released once", enters, leaves)
	}
	if _, err := service.SelfTestSlot(context.Background(), SelfTestSlotQuery{}); !errors.Is(err, errUnavailable) {
		t.Fatal("closing slot handed out", err)
	}
	if enters, leaves := h.admission.Counts(); enters != 2 || leaves != 2 {
		t.Fatal("refusal did not release the admission", enters, leaves)
	}
}

func TestSelfTestSlotWaitsForTheAdmissionAndRefusesEndedContexts(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	var nilContext context.Context
	for name, ctx := range map[string]context.Context{"cancelled": ended, "nil": nilContext} {
		if _, err := h.service.SelfTestSlot(ctx, SelfTestSlotQuery{}); !errors.Is(err, errUnavailable) {
			t.Fatal(name, "context admitted", err)
		}
	}
	h.admission.Hold()
	waiting, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := h.service.SelfTestSlot(waiting, SelfTestSlotQuery{})
		done <- err
	}()
	bound, release := context.WithTimeout(context.Background(), wait)
	defer release()
	if err := h.admission.AwaitWaiting(bound, 1); err != nil {
		t.Fatal("did not wait for the held admission", err)
	}
	stop()
	if err := <-done; !errors.Is(err, errUnavailable) {
		t.Fatal("cancelled waiter", err)
	}
	h.admission.Release()
	if _, err := h.service.SelfTestSlot(context.Background(), SelfTestSlotQuery{}); err != nil {
		t.Fatal("refused after release", err)
	}
}

func TestSelfTestsReadsTheSlotAtEachCall(t *testing.T) {
	h := newHarness(t)
	current := SelfTests(h.service)
	if slot, err := current(context.Background()); slot != nil || !errors.Is(err, errUnavailable) {
		t.Fatal("no slot handed out", slot, err)
	}
	opened := h.open("first")
	if slot, err := current(context.Background()); err != nil || SlotHandle(slot) != SlotHandle(opened) {
		t.Fatal("not the current slot", slot, err)
	}
}
