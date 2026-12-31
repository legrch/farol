package handoff

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Settle is the first part of the end: it takes no more, waits for the change and
// ends no lifetime. What it could not wait for stays unknown in Retire.
func TestSettleWaitsForAChangeAndEndsNoLifetime(t *testing.T) {
	s := served(controlling)
	release := held(t, s.Capability, true)
	settled := make(chan struct{})
	go func() { s.Settle(context.Background()); close(settled) }()
	select {
	case <-settled:
		t.Fatal("settled over a change under way")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	<-settled
	if s.retired.Load() != 0 {
		t.Fatal("the lifetime was ended", s.retired.Load())
	}
	if _, err := s.Enter(false); err != domain.ErrUnavailable {
		t.Fatal(err)
	}
	if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 1 {
		t.Fatal(err, s.retired.Load())
	}
	(*Capability)(nil).Settle(context.Background())

	s = served(controlling)
	s.patience = 20 * time.Millisecond
	release = held(t, s.Capability, true)
	s.Settle(context.Background())
	release()
	if err := s.Retire(context.Background()); !errors.Is(err, domain.ErrUnknown) || s.retired.Load() != 1 {
		t.Fatal("a change that outlasted the wait", err, s.retired.Load())
	}
}

// A change under way is unknown under an ended context at once, and stays so
// though it returned before the lifetime ended.
func TestAChangeUnderWayIsUnknownToAnEndedContext(t *testing.T) {
	s := served(controlling)
	release := held(t, s.Capability, true)
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	s.Settle(ended)
	release()
	for range 2 {
		if err := s.Retire(ended); !errors.Is(err, domain.ErrUnknown) || s.retired.Load() != 1 {
			t.Fatal(err, s.retired.Load())
		}
	}
}
