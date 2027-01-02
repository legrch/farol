package session

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestShutdownCancelsTheLifetimeBeforeWaitingForTheAdmission(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	h.calls.take()
	h.admission.Hold()
	released := false
	t.Cleanup(func() {
		if !released {
			h.admission.Release()
		}
	})
	done := make(chan error, 1)
	go func() {
		done <- h.service.Shutdown(context.Background())
	}()
	bound, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	if err := h.admission.AwaitWaiting(bound, 1); err != nil {
		t.Fatal("shutdown did not wait for the admission", err)
	}
	if h.lifetime.Err() == nil {
		t.Fatal("shutdown waited before cancelling the lifetime")
	}
	// The cancelled lifetime already ends the renewal; nothing else happens
	// before the admission.
	before := h.calls.take()
	if len(before) > 1 || len(before) == 1 && before[0] != "renewal joined" {
		t.Fatal("shutdown closed the slot without the admission", before)
	}
	h.admission.Release()
	released = true
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	after := slices.DeleteFunc(append(before, h.calls.take()...), func(call string) bool { return call == "renewal joined" })
	requireCalls(t, after, "guard close", "detach first", "transport close", "gate", "owner withdraw", "gate free")
}

func TestShutdownRevokesARetainedParticipantOnceAndNeverRetries(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	if _, err := h.close("close", nil); err != nil {
		t.Fatal(err)
	}
	if h.service.retained == nil {
		t.Fatal("clean ordinary close did not retain")
	}
	h.calls.take()
	h.root.withdrawErr = errors.New("lost revocation reply")
	if err := h.service.Shutdown(context.Background()); !errors.Is(err, h.root.withdrawErr) {
		t.Fatal("unacknowledged revocation not reported", err)
	}
	requireCalls(t, h.calls.take(), "gate", "withdraw retained participant-first", "gate free")
	h.root.withdrawErr = nil
	if err := h.service.Shutdown(context.Background()); err == nil {
		t.Fatal("a later shutdown forgot the unknown revocation")
	}
	requireCalls(t, h.calls.take())
	if h.service.retained == nil {
		t.Fatal("unknown revocation dropped the participant")
	}
}

func TestShutdownRevokesAndForgetsAnAcknowledgedRetainedParticipant(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	if _, err := h.close("close", nil); err != nil {
		t.Fatal(err)
	}
	h.calls.take()
	if err := h.service.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "gate", "withdraw retained participant-first", "gate free")
	if h.service.retained != nil {
		t.Fatal("acknowledged revocation kept the participant")
	}
}
