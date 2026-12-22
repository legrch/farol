package session

import (
	"context"
	"errors"
	"slices"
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
func TestOpenRenewalIsJoinedByShutdown(t *testing.T) {
	h := newHarness(t)
	if _, err := h.openWith(h.openCommand("open")); err != nil {
		t.Fatal(err)
	}
	_, done := h.renewal()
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

// Close and Shutdown with a renewal in flight cancel it and return only after
// it returned; the endpoint is closed after that join.
func TestCloseAndShutdownJoinARenewalInFlight(t *testing.T) {
	for _, path := range []string{"close", "shutdown"} {
		t.Run(path, func(t *testing.T) {
			h := newHarness(t)
			cancelled, release := make(chan struct{}), make(chan struct{})
			h.ports.onRenew = func(ctx context.Context) {
				<-ctx.Done()
				close(cancelled)
				<-release
				h.calls.add("renew returned")
			}
			opened, err := h.openWith(h.openCommand("open"))
			if err != nil {
				t.Fatal(err)
			}
			if !h.ports.timers.Fire(0, time.UnixMilli(1)) {
				t.Fatal("tick not delivered")
			}
			<-h.ports.renewed
			h.calls.take()
			done := make(chan error, 1)
			go func() {
				if path == "shutdown" {
					_, err := h.service.Shutdown(context.Background(), ShutdownCommand{})
					done <- err
					return
				}
				_, err := h.close("close", func(c *CloseCommand) { c.Binding = opened.Opened.Endpoint.Binding })
				done <- err
			}()
			select {
			case <-cancelled:
			case <-time.After(wait):
				t.Fatal("the renewal in flight was not cancelled")
			}
			select {
			case err := <-done:
				t.Fatal("returned before the renewal join", err)
			case <-time.After(20 * time.Millisecond):
			}
			close(release)
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(wait):
				t.Fatal("did not return after the renewal")
			}
			log := h.calls.take()
			if joined, closed := slices.Index(log, "renew returned"), slices.Index(log, "transport close"); joined < 0 || closed < joined {
				t.Fatal("endpoint closed before the renewal join", log)
			}
		})
	}
}
