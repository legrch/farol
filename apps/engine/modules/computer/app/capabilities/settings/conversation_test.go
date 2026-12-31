package settings

import (
	"context"
	"testing"
)

func TestConversationObservesTheOutcomeAndItsLifetime(t *testing.T) {
	ctx := context.Background()
	for _, unknown := range []bool{false, true} {
		s, _ := open(t, verified(t).With("setup.chatgpt.outcomeUnknown", unknown))
		got, changed, err := s.Observe(ctx)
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
		if next, _, err := s.Observe(ctx); err != nil || next == unknown {
			t.Fatal(next, err)
		}
		s.unread = true
		if _, _, err := s.Observe(ctx); err == nil {
			t.Fatal("unread settings")
		}
	}
	for _, s := range []*Capability{nil, New(Dependencies{})} {
		if _, _, err := s.Observe(ctx); err == nil {
			t.Fatal("missing document")
		}
	}
}

// A retiring or lost owner says nothing more, and what it said before is void.
func TestConversationEndsWithItsOwner(t *testing.T) {
	ctx := context.Background()
	for name, end := range map[string]func(*Capability){
		"quiesced": func(s *Capability) {
			s.Quiesce(ctx)
		},
		"lost": func(s *Capability) { s.lose() },
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := open(t, verified(t).With("setup.chatgpt.outcomeUnknown", false))
			_, changed, err := s.Observe(ctx)
			if err != nil {
				t.Fatal(err)
			}
			end(s)
			select {
			case <-changed:
			default:
				t.Fatal("the earlier observation still counts")
			}
			for range 2 {
				if _, signal, err := s.Observe(ctx); err == nil || signal != nil {
					t.Fatal("an ended owner answered", signal, err)
				}
			}
		})
	}
}
