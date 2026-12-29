package session

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

type guardDouble struct{ calls *calls }

// The nil and ended contexts of Enter are pinned through Fixture.Hold.
func TestAnOperationRefusesAWaiterWhoseContextEndsWithTheServiceRefusal(t *testing.T) {
	h := newHarness(t)
	h.admission.Hold()
	waiting, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := h.service.CurrentStopBinding(waiting, CurrentStopBindingQuery{})
		done <- err
	}()
	bound, release := context.WithTimeout(context.Background(), wait)
	defer release()
	if err := h.admission.AwaitWaiting(bound, 1); err != nil {
		t.Fatal("the operation did not wait for the held admission", err)
	}
	stop()
	if err := <-done; !errors.Is(err, errUnavailable) {
		t.Fatal("cancelled waiter", err)
	}
	h.admission.Release()
	if enters, leaves := h.admission.Counts(); enters != 0 || leaves != 0 {
		t.Fatal("a refused waiter took the admission", enters, leaves)
	}
}

// Every entry point waits for the one injected admission and releases it.
func TestEveryOperationWaitsForTheOneAdmission(t *testing.T) {
	h := newHarness(t)
	h.open("first")
	h.calls.take()
	operations := map[string]func() error{
		"close": func() error { _, err := h.close("close", nil); return err },
		"stop binding": func() error {
			_, err := h.service.CurrentStopBinding(context.Background(), CurrentStopBindingQuery{})
			return err
		},
		"verify close": func() error {
			_, err := h.service.VerifyOriginalClose(context.Background(), VerifyOriginalCloseQuery{})
			return err
		},
		"hold": func() error {
			release, err := FixtureOf(h.service).Hold(context.Background())
			if err == nil {
				release()
			}
			return err
		},
	}
	for _, name := range []string{"stop binding", "verify close", "hold", "close"} {
		h.admission.Hold()
		done := make(chan error, 1)
		go func() { done <- operations[name]() }()
		bound, cancel := context.WithTimeout(context.Background(), wait)
		if err := h.admission.AwaitWaiting(bound, 1); err != nil {
			cancel()
			h.admission.Release()
			t.Fatalf("%s did not wait for the held admission: %v", name, err)
		}
		cancel()
		select {
		case err := <-done:
			t.Fatalf("%s passed the held admission: %v", name, err)
		default:
		}
		if got := h.calls.take(); len(got) != 0 {
			t.Fatalf("%s acted while waiting: %v", name, got)
		}
		h.admission.Release()
		<-done
	}
	if enters, leaves := h.admission.Counts(); enters != leaves || enters != 5 {
		t.Fatal("admission not released exactly once per entry", enters, leaves)
	}
}

func TestCurrentStopBindingRefusesEveryIncompleteSlot(t *testing.T) {
	h := newHarness(t)
	query := func() error {
		_, err := h.service.CurrentStopBinding(context.Background(), CurrentStopBindingQuery{})
		return err
	}
	if err := query(); !errors.Is(err, errUnavailable) {
		t.Fatal("no slot", err)
	}
	slot := h.service.install(slotSpec[parts]{Guard: guardDouble{h.calls}, Owner: h.owner})
	slot.opened = connector.Opened{Endpoint: h.transport.endpoint}
	if err := query(); !errors.Is(err, errUnavailable) {
		t.Fatal("uncertain startup", err)
	}
	slot.startupUncertain = false
	slot.opened = connector.Opened{}
	if err := query(); !errors.Is(err, errUnavailable) {
		t.Fatal("no runtime", err)
	}
	slot.opened = connector.Opened{Endpoint: h.transport.endpoint}
	out, err := h.service.CurrentStopBinding(context.Background(), CurrentStopBindingQuery{})
	if err != nil || out.Binding != h.binding {
		t.Fatal("current binding", out, err)
	}
	h.service.current.closing = true
	if err := query(); !errors.Is(err, errUnavailable) {
		t.Fatal("closing", err)
	}
}
