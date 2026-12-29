package settings

import (
	"context"
	"testing"
)

func TestConversationObservesTheOutcomeAndItsLifetime(t *testing.T) {
	ctx := context.Background()
	for _, unknown := range []bool{false, true} {
		s, _ := open(t, verified(t).With("setup.chatgpt.outcomeUnknown", unknown))
		c := Conversations{Settings: s}
		got, changed, err := c.Observe(ctx)
		if err != nil || got != unknown || changed == nil {
			t.Fatal(got, changed, err)
		}
		select {
		case <-changed:
			t.Fatal("already invalid")
		default:
		}
		if !s.adopt(s.current().With("setup.chatgpt.outcomeUnknown", !unknown)) {
			t.Fatal("document lost")
		}
		select {
		case <-changed:
		default:
			t.Fatal("stale observation")
		}
		if next, _, err := c.Observe(ctx); err != nil || next == unknown {
			t.Fatal(next, err)
		}
		s.unread = true
		if _, _, err := c.Observe(ctx); err == nil {
			t.Fatal("unread settings")
		}
	}
	for _, s := range []*Service{nil, New(Dependencies{})} {
		if _, _, err := (Conversations{Settings: s}).Observe(ctx); err == nil {
			t.Fatal("missing document")
		}
	}
}
