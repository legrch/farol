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
	_, done := h.renewal()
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
	if _, err := h.close("close", nil); err != nil || h.service.current != nil {
		t.Fatal(err)
	}
}

// Shutdown cancels the lifetime before it joins the renewal.
// There is no renewal before a slot's Open. After it the current slot's own
// renewal runs under its cancel: the cancel ends it and its join closes, and
// after Close there is none.
func TestOpenStartsTheRenewalOfTheCurrentSlot(t *testing.T) {
	h := newHarness(t)
	if cancel, done := h.renewal(); cancel != nil || done != nil {
		t.Fatal("renewal without a slot")
	}
	if _, err := h.openWith(h.openCommand("open")); err != nil {
		t.Fatal(err)
	}
	cancel, done := h.renewal()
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
	if cancel, done := h.renewal(); cancel != nil || done != nil {
		t.Fatal("renewal after close")
	}
}

func TestOpenRenewalIsJoinedByShutdown(t *testing.T) {
	h := newHarness(t)
	if _, err := h.openWith(h.openCommand("open")); err != nil {
		t.Fatal(err)
	}
	_, done := h.renewal()
	if err := h.service.Shutdown(context.Background()); err != nil {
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
