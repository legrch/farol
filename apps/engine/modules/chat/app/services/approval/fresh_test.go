package approval

import (
	"context"
	"testing"

	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
)

func TestClockBoundsAgeBoundaryAndRollback(t *testing.T) {
	for _, now := range []uint64{0, maxSafeMillis + 1, ^uint64(0)} {
		s, _, clock := fixture(t)
		clock.now = now
		if g, err := approveOn(s, context.Background(), "first", 0, observation()); g != nil || err != domainapproval.Stale {
			t.Fatal(g != nil, err)
		}
		revision(t, s, 0)
	}
	s, _, clock := fixture(t)
	g := approve(t, s, "selected", 0)
	clock.now = 15000 // Exactly max age is accepted.
	accepted(t, g, "selected")
	clock.now = 15001
	refused(t, g, context.Background(), testScope, "selected", observation(), domainapproval.Stale)
	clock.now = 15000 // Earlier failed check established a clock watermark.
	refused(t, g, context.Background(), testScope, "selected", observation(), domainapproval.Stale)
	revision(t, s, 1)
	// Subtraction near the largest safe integer never overflows.
	s2, _, clock2 := fixture(t)
	clock2.now = maxSafeMillis - 1
	o := observation()
	o.ObservedAtMillis, o.ExpiresAtMillis = maxSafeMillis-5001, maxSafeMillis
	near, err := approveOn(s2, context.Background(), "near-limit", 0, o)
	if near == nil || err != nil {
		t.Fatal(err)
	}
	clock2.now = maxSafeMillis
	refused(t, near, context.Background(), testScope, "near-limit", o, domainapproval.Stale)
}
