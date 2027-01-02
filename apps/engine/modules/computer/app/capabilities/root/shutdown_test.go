package root

import (
	"context"
	"slices"
	"testing"
	"time"
)

func TestShutdownSettlesWithinFiveSeconds(t *testing.T) {
	d := newFixture(t).dependencies()
	var bound time.Duration
	cancelled := false
	d.Deadlines = deadlineStub(func(parent context.Context, within time.Duration) (context.Context, context.CancelFunc) {
		bound = within
		ctx, cancel := context.WithCancel(parent)
		return ctx, func() { cancelled = true; cancel() }
	})
	c, o, _ := opened(t, d)
	if err := c.Shutdown(func() { o.ended = append(o.ended, "log") }); err != nil || !slices.Equal(o.ended, []string{"log", "session"}) {
		t.Fatal(err, o.ended)
	}
	if bound != 5*time.Second || !cancelled {
		t.Fatal("bound", bound, cancelled)
	}
	var none *Capability[methods]
	closed := false
	if err := none.Shutdown(func() { closed = true }); err != nil || !closed {
		t.Fatal("not composed", err, closed)
	}
}
