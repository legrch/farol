package lifecycle

import (
	"context"
	"testing"

	"github.com/legrch/farol/modules/chat/domain/browser"
)

func TestLateObservationCancellationCannotPublish(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "pear")
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	b.observeHook = func(browser.ObserveRequest) {
		if err := c.Cancel(context.Background()); err != Unsettled {
			t.Fatalf("cancel=%v", err)
		}
	}
	if err := c.Observe(context.Background(), 100); err != Unsettled {
		t.Fatal("late observation published")
	}
	if c.handle.output.Accepted || c.handle.frames.Snapshot().LastSequence != 0 || len(b.sent) != 1 {
		t.Fatal("late observation reopened")
	}
}

func TestObservationMismatchNeverRebindsOrResends(t *testing.T) {
	for _, fault := range []string{"binding", "sequence", "user", "size", "error", "gap"} {
		t.Run(fault, func(t *testing.T) {
			s, b, _, _ := conversationOwner(t)
			c, _ := createPrepared(t, s)
			b.events = observations("user-1", "reply-1", "pear")
			if err := c.Send(context.Background(), 100); err != nil {
				t.Fatal(err)
			}
			observeOK(t, c)
			b.observeFault = fault
			if err := c.Observe(context.Background(), 100); err != Unsettled {
				t.Fatalf("Observe=%v", err)
			}
			if c.handle.output.Text() != "" || len(b.sent) != 1 {
				t.Fatal("mismatched observation published or resent")
			}
		})
	}
}
