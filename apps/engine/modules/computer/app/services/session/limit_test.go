package session

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Attempts are bounded per window, not per lifetime; a clock that moved
// backwards keeps an attempt inside the window. A claimed attempt counts even
// when its Open is refused later.
func TestOpenAttemptsAreBoundedPerWindow(t *testing.T) {
	h := newHarness(t)
	h.ports.settingsErr = errors.New("refused")
	for range openBurst {
		if _, err := h.openWith(h.openCommand(fmt.Sprint("open-", len(h.service.recentOpens)))); !errors.Is(err, h.ports.settingsErr) {
			t.Fatal("refused inside the allowance", err)
		}
	}
	h.calls.take()
	reached := func() bool {
		t.Helper()
		out, err := h.service.OpenLimit(context.Background(), OpenLimitQuery{})
		if err != nil {
			t.Fatal(err)
		}
		if out.Reached == out.Until.IsZero() {
			t.Fatal("the time of the next open", out)
		}
		return out.Reached
	}
	if !reached() {
		t.Fatal("a spent window reads as room")
	}
	_, err := h.openWith(h.openCommand("beyond"))
	var limited *limited
	var unpublished *Unpublished
	if !errors.Is(err, errUnavailable) || !errors.As(err, &unpublished) || !errors.As(err, &limited) ||
		limited.Code() != capability.CodeStartLimit || !limited.Until.Equal(h.clock.now.Add(openWindow)) || len(h.calls.take()) != 0 {
		t.Fatal("burst beyond the allowance admitted", err)
	}
	start := h.clock.now
	h.clock.now = start.Add(-openWindow)
	if h.service.openAttemptAvailable() {
		t.Fatal("a clock moved backwards widened the window")
	}
	h.clock.now = start.Add(openWindow)
	if reached() || !h.service.openAttemptAvailable() || len(h.service.recentOpens) != 0 {
		t.Fatal("attempts outside the window were kept")
	}
}
