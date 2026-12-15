package session

import (
	"context"
	"errors"
	"testing"
	"time"
)

// The started slot renews once per tick with its own attachment until a
// failed attempt ends the renewal; its Close stops the ticker and joins it.
func TestOpenRenewalTicksUntilAFailedAttempt(t *testing.T) {
	h := newHarness(t)
	if _, err := h.openWith(h.openCommand("open")); err != nil {
		t.Fatal(err)
	}
	_, done := FixtureOf(h.service).Renewal()
	for i := range 2 {
		if !h.ports.timers.Fire(0, time.UnixMilli(int64(i))) {
			t.Fatal("tick not delivered")
		}
		select {
		case a := <-h.ports.renewed:
			if a.name != "opened" {
				t.Fatal("renewed", a)
			}
		case <-time.After(wait):
			t.Fatal("no renewal")
		}
	}
	h.ports.renewErr = errors.New("expired")
	for !h.ports.timers.Fire(0, time.UnixMilli(3)) {
		time.Sleep(time.Millisecond)
	}
	<-h.ports.renewed
	select {
	case <-done:
	case <-time.After(wait):
		t.Fatal("a failed renewal did not end it")
	}
	if !h.ports.timers.Stopped(0) {
		t.Fatal("ticker kept")
	}
	if _, err := h.close("close", nil); err != nil || FixtureOf(h.service).Current() != nil {
		t.Fatal(err)
	}
}

// Shutdown cancels the lifetime before it joins the renewal.
func TestOpenRenewalIsJoinedByShutdown(t *testing.T) {
	h := newHarness(t)
	if _, err := h.openWith(h.openCommand("open")); err != nil {
		t.Fatal(err)
	}
	_, done := FixtureOf(h.service).Renewal()
	if _, err := h.service.Shutdown(context.Background(), ShutdownCommand{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	default:
		t.Fatal("Shutdown returned before the renewal join")
	}
	if h.lifetime.Err() == nil || !h.ports.timers.Stopped(0) {
		t.Fatal("lifetime or ticker")
	}
}
