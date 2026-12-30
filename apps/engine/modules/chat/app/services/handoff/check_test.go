package handoff

import (
	"context"
	"testing"

	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
)

func TestCheckRefusesInItsOrder(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	s, _ := New(&memoryStore{})
	if err := s.check(context.Background()); err != nil {
		t.Fatal("usable owner refused", err)
	}
	if err := s.check(nil); err != Invalid {
		t.Fatal("missing context", err)
	}
	if err := s.check(cancelled); err != domainhandoff.Cancelled {
		t.Fatal("cancelled context", err)
	}
	s.uncertain = true
	if err := s.check(cancelled); err != Unknown {
		t.Fatal("uncertainty precedes cancellation", err)
	}
}
