package session

import (
	"context"
	"errors"
	"fmt"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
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
		until, err := h.service.OpenLimit(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if until != nil && until.IsZero() {
			t.Fatal("the time of the next open", until)
		}
		return until != nil
	}
	if !reached() {
		t.Fatal("a spent window reads as room")
	}
	_, err := h.openWith(h.openCommand("beyond"))
	var limited *limited
	var unpublished *domain.UnpublishedError
	if !refusal.Is(err, workspace.Unavailable()) || !errors.As(err, &unpublished) || !errors.As(err, &limited) ||
		limited.Code() != capabilityport.CodeStartLimit || !limited.Until.Equal(h.clock.now.Add(openWindow)) || len(h.calls.take()) != 0 {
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
