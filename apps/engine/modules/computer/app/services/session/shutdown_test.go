package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func requireCalls(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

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
		_, err := h.service.Shutdown(context.Background(), ShutdownCommand{})
		done <- err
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
	requireCalls(t, after, "guard close", "detach first", "transport close", "owner withdraw")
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
	if _, err := h.service.Shutdown(context.Background(), ShutdownCommand{}); !errors.Is(err, h.root.withdrawErr) {
		t.Fatal("unacknowledged revocation not reported", err)
	}
	requireCalls(t, h.calls.take(), "withdraw retained participant-first")
	h.root.withdrawErr = nil
	if _, err := h.service.Shutdown(context.Background(), ShutdownCommand{}); err == nil {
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
	if _, err := h.service.Shutdown(context.Background(), ShutdownCommand{}); err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "withdraw retained participant-first")
	if h.service.retained != nil {
		t.Fatal("acknowledged revocation kept the participant")
	}
}
